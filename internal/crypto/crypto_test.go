package crypto

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

// What capiflow sealed before its vault had a repository of its own still opens. A database in use
// depends on this: do not make these values again.
func TestSealedBefore(t *testing.T) {
	ctx := context.Background()
	wrapped, err := base64.StdEncoding.DecodeString("AW34MD3UEEWqDXYBKv2/UUIS8YsG32CQAp7dGPgYx0Us5POGO9WixM7t2JUDOplACtoALVKE/KHUjQz1")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := base64.StdEncoding.DecodeString("TEZ2MhNka19hNFFXUGRuRkNBSi1jbUt61agH9yC9y1FtZjRRnNTI78TZ3H6eGDseHcCC70m176FriCQ=")
	if err != nil {
		t.Fatal(err)
	}
	keys := &MemoryKeys{}
	if err := keys.CreateDataKey(ctx, &DataKey{ID: "dk_a4QWPdnFCAJ-cmKz", WorkspaceID: "ws1", Wrapped: wrapped, Active: true}); err != nil {
		t.Fatal(err)
	}
	v, err := NewVault([]byte("0123456789abcdef0123456789abcdef"), keys)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := v.Decrypt(ctx, "ws1", sealed); err != nil || string(got) != "made up" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestMasterKeyFromEnv(t *testing.T) {
	t.Setenv("CAPIFLOW_MASTER_KEY_FILE", "")
	t.Setenv("CAPIFLOW_MASTER_KEY", "")
	if _, err := MasterKeyFromEnv(); !errors.Is(err, ErrNoMasterKey) || !strings.Contains(err.Error(), "capiflow local keygen") {
		t.Errorf("without a key: %v", err)
	}
	t.Setenv("CAPIFLOW_MASTER_KEY", GenerateKey())
	if _, err := MasterKeyFromEnv(); err != nil {
		t.Error(err)
	}
}
