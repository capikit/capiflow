package native

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/netguard"
	"github.com/capikit/capiflow/internal/nodes"
)

// repository is where a step gets files from: a repository, as it was at a
// commit, a branch or a tag.
type repository struct {
	address  string // as in the browser, or as cloned over HTTPS
	ref      string
	provider string // the git host: github, gitlab, gitea or auto
	token    string
}

func (r repository) String() string { return fmt.Sprintf("%s at %s", r.address, r.ref) }

// repositoryParams are the settings of a step that reads a repository. After
// trigger.git the first two are right as they are.
func repositoryParams() []nodes.ParamSpec {
	return []nodes.ParamSpec{
		{Name: "repository", Label: "Repository", Type: nodes.TString, Required: true, Default: "{{ $json.url }}", Placeholder: "https://github.com/owner/name"},
		{Name: "ref", Label: "Commit, branch or tag", Type: nodes.TString, Required: true, Default: "{{ $json.commit }}", Placeholder: "main"},
		{Name: "provider", Label: "Git host", Type: nodes.TOptions, Default: "auto", Options: []nodes.Option{
			{Value: "auto", Label: "Tell from the address"}, {Value: "github", Label: "GitHub"}, {Value: "gitlab", Label: "GitLab"}, {Value: "gitea", Label: "Gitea or Forgejo"}}},
	}
}

// askedRepository reads those settings for an item. The connection, when the
// step has one, is a token that can read the repository.
func askedRepository(c nodes.Context, i int) (repository, error) {
	var r repository
	for name, to := range map[string]*string{"repository": &r.address, "ref": &r.ref, "provider": &r.provider} {
		v, err := c.String(name, i)
		if err != nil {
			return r, err
		}
		*to = strings.TrimSpace(v)
	}
	_, cred, err := c.Credential()
	if err != nil {
		return r, err
	}
	r.token, _ = cred["token"].(string)
	_, err = r.request()
	return r, err
}

// request asks for the repository's files at the ref, the way each git host
// serves them.
func (r repository) request() (*http.Request, error) {
	u, err := url.Parse(r.address)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("the repository is an https:// address, like https://github.com/owner/name")
	}
	name := strings.Trim(strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git"), "/")
	if name == "" || !strings.Contains(name, "/") {
		return nil, errors.New("the repository address needs the owner and the name, like https://github.com/owner/name")
	}
	if r.ref == "" {
		return nil, errors.New("set the commit, branch or tag to get")
	}
	host, provider := strings.ToLower(u.Hostname()), r.provider
	if provider == "" || provider == "auto" {
		switch {
		case host == "github.com":
			provider = "github"
		case strings.Contains(host, "gitlab"):
			provider = "gitlab"
		case strings.Contains(host, "gitea") || strings.Contains(host, "forgejo") || host == "codeberg.org":
			provider = "gitea"
		default:
			return nil, fmt.Errorf("choose the git host of %s (GitHub, GitLab, Gitea or Forgejo)", u.Host)
		}
	}
	base := u.Scheme + "://" + u.Host
	var target string
	h := http.Header{}
	switch provider {
	case "github":
		api := base + "/api/v3" // GitHub Enterprise Server
		if host == "github.com" {
			api = "https://api.github.com"
		}
		target = api + "/repos/" + name + "/tarball/" + url.PathEscape(r.ref)
		h.Set("Accept", "application/vnd.github+json")
		if r.token != "" {
			h.Set("Authorization", "Bearer "+r.token)
		}
	case "gitlab":
		target = base + "/api/v4/projects/" + url.PathEscape(name) + "/repository/archive.tar.gz?sha=" + url.QueryEscape(r.ref)
		if r.token != "" {
			h.Set("PRIVATE-TOKEN", r.token)
		}
	case "gitea":
		target = base + "/api/v1/repos/" + name + "/archive/" + url.PathEscape(r.ref) + ".tar.gz"
		if r.token != "" {
			h.Set("Authorization", "token "+r.token)
		}
	default:
		return nil, errors.New("unknown git host: " + provider)
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header = h
	return req, nil
}

// open downloads the repository's files: a .tar.gz with one folder at the
// top. The address comes from the step: it goes through the outbound guard.
func (r repository) open(ctx context.Context) (io.ReadCloser, error) {
	req, err := r.request()
	if err != nil {
		return nil, err
	}
	res, err := netguard.Client(0).Do(req.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("could not reach the git host: %w", err)
	}
	if res.StatusCode == http.StatusOK {
		return res.Body, nil
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("the git host refused access to %s (%d): choose a connection with a token that can read it", r.address, res.StatusCode)
	case http.StatusNotFound:
		return nil, fmt.Errorf("%s was not found; a private repository answers this way without a token", r)
	}
	return nil, fmt.Errorf("the git host answered %d for %s", res.StatusCode, r.address)
}

// fetchTime is how long downloading a repository may take.
const fetchTime = 10 * time.Minute

// gitFetch puts a repository's files, at one commit, in a folder of a volume
// of the capibox, where an image build or a job reads them.
func gitFetch() nodes.Node {
	return define(nodes.Descriptor{
		Type: "git.fetch", DisplayName: "Get the code", Category: "infra", Icon: "git-branch", Risk: nodes.RiskWrite, Check: true,
		Description: "Downloads a repository's files at a commit, branch or tag into a folder of a volume of the capibox, for an image build or a job to use.",
		Credentials: []string{"httpBearer"}, CredentialOptional: true,
		Params: append(repositoryParams(),
			nodes.ParamSpec{Name: "volume", Label: "Volume", Type: nodes.TString, Required: true, Placeholder: "shop-src", NoExpr: true, Pick: "volume",
				Description: "Created when it does not exist."},
			nodes.ParamSpec{Name: "folder", Advanced: true, Label: "Folder in the volume", Type: nodes.TString, Default: "src",
				Description: "Emptied before the files are written, so it holds exactly that commit."},
			capiboxParam()),
		AgentHints: `Right after trigger.git the defaults already point at the pushed commit; after another step, name the trigger: repository "{{ $('When the code changes').first().json.url }}" and ref ".json.commit". A private repository needs a Bearer token connection (an access token of the git host that can read it); the capibox is chosen in "capibox", and only when the workspace has several. ` +
			`Output: {"repository","ref","volume","folder","files","bytes"}. Next: capibox.build (a build of the capibox whose context is this volume and folder) or capibox.job (a job that mounts the volume). ` +
			`To apply the YAML files that the repository brings, use files.apply: it reads them from the repository by itself.`,
	}, func(c nodes.Context) (nodes.Result, error) {
		out, err := perItem(c, 1, func(i int, _ domain.Item) ([]domain.Item, error) {
			repo, err := askedRepository(c, i)
			if err != nil {
				return nil, err
			}
			volume, _ := c.Raw("volume").(string)
			if volume = strings.ToLower(strings.TrimSpace(volume)); volume == "" {
				return nil, errors.New("set the volume to put the code in")
			}
			folder, err := c.String("folder", i)
			if err != nil {
				return nil, err
			}
			if folder = strings.Trim(strings.TrimSpace(folder), "/"); folder == "" {
				folder = "src"
			}
			item := domain.Item{"repository": repo.address, "ref": repo.ref, "volume": volume, "folder": folder}
			box, err := namedCapibox(c)
			if err != nil {
				return nil, err
			}
			if c.Check() {
				item["changed"], item["action"] = true, "fetch"
				return []domain.Item{item}, nil
			}
			ctx, cancel := context.WithTimeout(c.Ctx(), fetchTime)
			defer cancel()
			archive, err := repo.open(ctx)
			if err != nil {
				return nil, err
			}
			defer archive.Close()
			got, err := box.Unpack(ctx, volume, folder, 1, archive)
			if err != nil {
				return nil, err
			}
			item["files"], item["bytes"] = got.Files, got.Bytes
			c.Audit("git.fetch", repo.address, map[string]any{"ref": repo.ref, "volume": volume, "folder": folder})
			return []domain.Item{item}, nil
		})
		return nodes.Main(out), err
	})
}

// Limits of the files that one step applies. Together they fit in one request
// to the API (10 MB), which is how they are applied.
const (
	applyMaxFiles = 200
	applyMaxFile  = 1 << 20
	applyMaxBytes = 4 << 20
	// What is read of an archive to find them, unpacked.
	archiveMaxBytes = 2 << 30
)

// errNoFiles means that there is nothing to apply where the step looks.
var errNoFiles = errors.New("no files")

// noFiles is errNoFiles in words.
type noFiles string

func (e noFiles) Error() string        { return string(e) }
func (e noFiles) Is(target error) bool { return target == errNoFiles }

// yamlFiles reads the YAML files directly in a folder of a repository's
// archive, or one file. A link is not followed.
func yamlFiles(archive io.Reader, at string) ([]nodes.File, error) {
	if slices.Contains(strings.Split(at, "/"), "..") {
		return nil, errors.New("the folder is in the repository: write it without ..")
	}
	at = path.Clean("/" + strings.TrimSpace(at))[1:]
	if at == "" {
		at = "."
	}
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return nil, errors.New("the git host did not answer with the repository's files")
	}
	tr := tar.NewReader(&atMost{r: gz, left: archiveMaxBytes})
	var files []nodes.File
	size := 0
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the repository's files cannot be read: %w", err)
		}
		_, name, inside := strings.Cut(path.Clean("/" + h.Name)[1:], "/") // the archive's own top folder
		if !inside || !isYAML(name) || name != at && (path.Dir(name) != at || strings.HasPrefix(path.Base(name), ".")) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeReg:
		case tar.TypeSymlink, tar.TypeLink:
			return nil, fmt.Errorf("%s: it is a link, and links are not followed: put the file itself in the folder", name)
		default:
			continue
		}
		if len(files) == applyMaxFiles {
			return nil, fmt.Errorf("%q has more than %d YAML files, the most that a step applies", at, applyMaxFiles)
		}
		if h.Size > applyMaxFile {
			return nil, fmt.Errorf("%s: it is larger than %d MB", name, applyMaxFile>>20)
		}
		if size += int(h.Size); size > applyMaxBytes {
			return nil, fmt.Errorf("the YAML files of %q are larger than %d MB together", at, applyMaxBytes>>20)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files = append(files, nodes.File{Name: name, Data: data})
	}
	if len(files) == 0 {
		where := fmt.Sprintf("in the folder %q of the repository", at)
		if at == "." {
			where = "at the top of the repository"
		}
		if isYAML(at) {
			return nil, noFiles(fmt.Sprintf("the repository has no file %s", at))
		}
		return nil, noFiles("there is no .yaml or .yml file " + where)
	}
	slices.SortFunc(files, func(a, b nodes.File) int { return strings.Compare(a.Name, b.Name) })
	return files, nil
}

func isYAML(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".yaml" || ext == ".yml"
}

// atMost fails once more than left bytes were read.
type atMost struct {
	r    io.Reader
	left int64
}

func (a *atMost) Read(p []byte) (int, error) {
	if a.left <= 0 {
		return 0, errors.New("it is too large")
	}
	n, err := a.r.Read(p[:min(int64(len(p)), a.left)])
	a.left -= int64(n)
	return n, err
}
