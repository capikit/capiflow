package native

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/changes"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/nodes"
)

// applyFiles is the step that makes things as the YAML files of a repository
// say: this workspace's tables, workflows and apps, and the containers,
// domains, jobs… of a capibox. A push changes not only a program's image but
// what the program is: its port, its variables, its address. Of this
// workspace it changes what a person could (nodes.Files), because whoever may
// push decides what the files say; of the capibox, what its API key may.
func applyFiles() nodes.Node {
	return define(nodes.Descriptor{
		Type: nodes.ApplyFiles, DisplayName: "Apply files", Category: "infra", Icon: "folder-sync", Risk: nodes.RiskWrite, Check: true,
		Description: "Makes things as the YAML files of a repository say: the tables, workflows and apps of this workspace, and the containers, domains and jobs of a capibox. What is already as its file says is left alone, and a file that goes away deletes nothing.",
		Credentials: []string{"httpBearer"}, CredentialOptional: true,
		Params: append(repositoryParams(),
			nodes.ParamSpec{Name: "folder", Label: "Folder or file", Type: nodes.TString, Default: "deploy",
				Description: "In the repository. Of a folder, the .yaml and .yml files directly in it."},
			nodes.ParamSpec{Name: "secrets", Label: "Secrets the files may use", Type: nodes.TString, Placeholder: "shop-db, shop-mail", NoExpr: true,
				Description: "Secrets of the capibox. Whoever changes the repository decides what the files say, so a file that gives a program a secret not named here is refused."},
			nodes.ParamSpec{Name: "wait", Label: "Wait until it works", Type: nodes.TBoolean, Default: true,
				Description: "The step ends when every container that changed is ready, and fails with the reason when a new version is refused."},
			nodes.ParamSpec{Name: "dryRun", Advanced: true, Label: "Only say what would change", Type: nodes.TBoolean, Default: false,
				Description: "Nothing is created or changed."},
			capiboxParam()),
		AgentHints: `Right after trigger.git the defaults already point at the pushed commit: only the folder is left to say (the repository's own, like deploy, or one file). After another step they find nothing, so name the step that has them: repository "{{ $('Get the code').first().json.repository }}" and ref "{{ $('Get the code').first().json.ref }}" of a git.fetch, or "{{ $('When the code changes').first().json.url }}" and ".json.commit" of the trigger. It reads the files from the repository by itself, with the step's connection (an access token of the git host); the capibox is chosen in "capibox", and only when the workspace has several. ` +
			`The files are those of capiflow apply (table:, workflow:, app:) and of a capibox (kind: container, domain, volume, build, job…), several documents in one separated by ---. They are all checked first, then applied, the capibox's before the workspace's; workflows are published. ` +
			`In this workspace it acts as the person who published the workflow, with what that person may do now (a test: as who runs it), never more; in the capibox, with its API key. A program gets a secret it did not read before only when "secrets" names it and the key may manage secrets. ` +
			`Refused: a workflow that has a step like this one, the running one too (keep its file out of the folder). ` +
			`Output: one item for each thing the files describe: {"kind","name","action":"created|updated|unchanged","changed","file","detail","note","version"}, and for a container {state,reason,message,summary}. ` +
			`capibox.build and capibox.action restart after it still run once; to do anything else once, put it before or join the items first. ` +
			`Push to deploy: trigger.git -> git.fetch (the code into a volume) -> files.apply of the one file with kind: build -> capibox.build -> files.apply of the folder -> capibox.action restart of the container that runs the image.`,
	}, func(c nodes.Context) (nodes.Result, error) {
		files, err := c.Files()
		if err != nil {
			return nil, err
		}
		names, _ := c.Raw("secrets").(string)
		secrets := strings.FieldsFunc(strings.ToLower(names), func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
		seen := asked{}
		out, err := perItem(c, 1, func(i int, _ domain.Item) ([]domain.Item, error) {
			repo, err := askedRepository(c, i)
			if err != nil {
				return nil, err
			}
			folder, err := c.String("folder", i)
			if err != nil {
				return nil, err
			}
			if folder = strings.Trim(strings.TrimSpace(folder), "/"); !seen.first(i, repo.address, repo.ref, folder) {
				return nil, nil
			}
			dry, err := c.Bool("dryRun", i)
			if err != nil {
				return nil, err
			}
			set, err := filesOf(c.Ctx(), repo, folder)
			if err != nil {
				return nil, err
			}
			there := &onCapibox{c: c, secrets: secrets}
			dry = dry || c.Check()
			done, err := files.Apply(c.Ctx(), set, nodes.FilesOpts{DryRun: dry, Capibox: there.apply})
			items := appliedItems(c, done, dry)
			if err != nil {
				return nil, err // what was applied before it stays, and is in the log
			}
			if !slices.ContainsFunc(done, nodes.Applied.Changed) {
				c.Log("Nothing to change: everything is already as the files say (%d in %d)", len(done), len(set))
			}
			if wait, _ := c.Bool("wait", i); wait && !dry {
				err = there.settle(items)
			}
			return items, err
		})
		return nodes.Main(out), err
	})
}

func filesOf(ctx context.Context, repo repository, folder string) ([]nodes.File, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTime)
	defer cancel()
	archive, err := repo.open(ctx)
	if err != nil {
		return nil, err
	}
	defer archive.Close()
	return yamlFiles(archive, folder)
}

// asked are the things the items before asked for: several items (one for
// each thing of the files that were applied, say) that ask for the same build
// or restart get it once.
type asked map[string]int

// first reports whether item i is the first to ask for it.
func (a asked) first(i int, what ...any) bool {
	key := fmt.Sprintf("%q", what)
	if by, ok := a[key]; ok && by != i {
		return false
	}
	a[key] = i
	return true
}

// onCapibox applies the documents that belong to a capibox.
type onCapibox struct {
	c       nodes.Context
	secrets []string
	box     *capibox.Client
}

// apply applies them all in one request: the capibox knows in which order.
func (o *onCapibox) apply(ctx context.Context, docs []nodes.File, dry bool) ([]nodes.Applied, error) {
	var text strings.Builder
	from := map[string]string{} // KIND/NAME: the file it is in
	for _, d := range docs {
		var is struct{ Kind, Name string }
		if err := yaml.Unmarshal(d.Data, &is); err != nil {
			return nil, fmt.Errorf("%s: not valid YAML: %w", d.Name, err)
		}
		from[thing(is.Kind, is.Name)] = d.Name
		text.WriteString("---\n")
		text.Write(d.Data)
		text.WriteString("\n")
	}
	if o.box == nil {
		box, err := namedCapibox(o.c)
		if err != nil {
			return nil, fmt.Errorf("%s is for a capibox: %w", docs[0].Name, err)
		}
		o.box = box
	}
	done, err := o.box.Apply(ctx, text.String(), capibox.ApplyOpts{DryRun: dry, Secrets: o.secrets})
	out := make([]nodes.Applied, len(done))
	for i, d := range done {
		out[i] = nodes.Applied{File: from[thing(d.Kind, d.Name)], Kind: d.Kind, Name: d.Name, Action: d.Action, Changes: d.Changes}
		if d.Message != "" {
			out[i].Notes = []string{d.Message}
		}
		if d.Changed() && !dry {
			o.c.Audit("capibox."+d.Kind+"."+d.Action, d.Name, map[string]any{"file": out[i].File})
		}
	}
	var refused *capibox.Error
	if errors.As(err, &refused) && refused.Resource != "" {
		kind, name, _ := strings.Cut(refused.Resource, "/")
		if file := from[thing(kind, name)]; file != "" {
			err = fmt.Errorf("%s: %w", file, err)
		}
	}
	return out, err
}

func thing(kind, name string) string {
	return strings.ToLower(strings.TrimSpace(kind) + "/" + strings.TrimSpace(name))
}

// settle waits until the containers that changed work, and adds to the items
// how each container is. Every one that does not work is told.
func (o *onCapibox) settle(items []domain.Item) error {
	var bad []error
	for _, item := range items {
		if item["kind"] != "container" {
			continue
		}
		name, _ := item["name"].(string)
		is, err := o.box.Get(o.c.Ctx(), "container", name)
		if err != nil {
			return err
		}
		if item["changed"] != true {
			tell(item, is.Status)
			continue
		}
		build, built := o.builtThere(is)
		if build != "" && built.State == "idle" {
			note := fmt.Sprintf("not waited for: it starts once its image is built (Build image, %s)", build)
			item["note"] = note
			o.c.Log("container/%s: %s", name, note)
			continue
		}
		w, err := o.box.Wait(o.c.Ctx(), "container", name, "")
		if err != nil {
			return err
		}
		tell(item, capibox.Status{State: w.State, Reason: w.Reason, Message: w.Message, Summary: w.Summary})
		if !w.Works {
			why := cmp.Or(w.Problem, w.Message, w.Summary)
			if build != "" {
				why += fmt.Sprintf("\nIt ran the image %s as it was built before. Put the step Build image before this one, and a push can change the program and its file together", build)
			}
			bad = append(bad, fmt.Errorf("%v: %s", item["file"], why))
		}
	}
	return errors.Join(bad...)
}

// builtThere is the build of the capibox that makes a container's image, and
// how it is; "" when the image comes from elsewhere.
func (o *onCapibox) builtThere(is capibox.Object) (string, capibox.Status) {
	image, _ := is.Spec["image"].(string)
	name, local := strings.CutPrefix(image, "local/")
	if !local {
		return "", capibox.Status{}
	}
	name, _, _ = strings.Cut(name, ":")
	b, err := o.box.Get(o.c.Ctx(), "build", name)
	if err != nil {
		return "", capibox.Status{}
	}
	return name, b.Status
}

// tell adds how something of the capibox is to what a step passes on.
func tell(item domain.Item, st capibox.Status) {
	item["state"], item["reason"], item["message"], item["summary"] = st.State, st.Reason, st.Message, st.Summary
}

// appliedItems is what the step passes on; it says in the log what changed.
func appliedItems(c nodes.Context, done []nodes.Applied, dry bool) []domain.Item {
	items := make([]domain.Item, 0, len(done))
	for _, a := range done {
		item := domain.Item{"kind": a.Kind, "name": a.Name, "action": a.Action, "changed": a.Changed(), "file": a.File}
		detail, note := changesOf(a.Changes), strings.Join(a.Notes, "\n")
		for key, v := range map[string]any{"dryRun": dry, "version": a.Version, "detail": detail, "note": note} {
			if nodes.Truthy(v) {
				item[key] = v
			}
		}
		if a.Changed() {
			verb := a.Action
			if dry {
				verb = "would be " + verb
			}
			c.Log("%s", strings.TrimSpace(fmt.Sprintf("%s/%s %s (%s)\n%s", a.Kind, a.Name, verb, a.File, detail)))
		}
		if note != "" {
			c.Log("%s: %s", a.File, note)
		}
		items = append(items, item)
	}
	return items
}

// maxChangeLines is how many changed fields of one thing are told.
const maxChangeLines = 20

func changesOf(all []changes.Change) string {
	text := changes.Text(all[:min(len(all), maxChangeLines)])
	if more := len(all) - maxChangeLines; more > 0 {
		text += fmt.Sprintf("… and %d more", more)
	}
	return strings.TrimSpace(text)
}
