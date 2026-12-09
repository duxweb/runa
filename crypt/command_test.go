package crypt

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	runacommand "github.com/duxweb/runa/command"
	cli "github.com/urfave/cli/v3"
)

func runTestCommand(t *testing.T, cmd runacommand.Command, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	flags := &runacommand.FlagSet{}
	if withFlags, ok := cmd.(interface{ Flags(*runacommand.FlagSet) }); ok {
		withFlags.Flags(flags)
	}
	var runErr error
	cliCmd := &cli.Command{
		Name:   cmd.Name(),
		Flags:  flags.CLIFlags(),
		Writer: &buf,
		Action: func(ctx context.Context, c *cli.Command) error {
			runErr = cmd.Run(ctx, runacommand.NewContext(nil, c))
			return runErr
		},
	}
	_ = cliCmd.Run(t.Context(), append([]string{cmd.Name()}, args...))
	return buf.String(), runErr
}

func TestUpdateConfigFilePreservesTablesAndReplacesEmptySecret(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config", "app.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// File starting directly with a [docs] section: secret must go BEFORE [docs].
	initial := "# App configuration\n[docs]\nusername = \"admin\"\n"
	if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
		t.Fatalf("write initial: %v", err)
	}
	if err := UpdateConfigFile(path, "top-level-secret-1", nil); err != nil {
		t.Fatalf("UpdateConfigFile: %v", err)
	}

	var decoded struct {
		Secret string `toml:"secret"`
		Docs   struct {
			Username string `toml:"username"`
		} `toml:"docs"`
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if _, err := toml.Decode(string(raw), &decoded); err != nil {
		t.Fatalf("decode: %v\ncontent:\n%s", err, raw)
	}
	if decoded.Secret != "top-level-secret-1" || decoded.Docs.Username != "admin" {
		t.Fatalf("decoded = %+v", decoded)
	}

	// Replace empty secret = "" and multi-line previous_secrets cleanly.
	withEmpty := "secret = \"\"\nprevious_secrets = [\n  \"old-a\",\n  \"old-b\",\n]\n\n[docs]\nusername = \"admin\"\n"
	if err := os.WriteFile(path, []byte(withEmpty), 0o600); err != nil {
		t.Fatalf("write empty: %v", err)
	}
	if err := UpdateConfigFile(path, "new-secret-2", []string{"old-c", "old-a"}); err != nil {
		t.Fatalf("UpdateConfigFile replace: %v", err)
	}
	parsed, _, err := readAppSecretFile(path)
	if err != nil {
		t.Fatalf("readAppSecretFile: %v", err)
	}
	if parsed.Secret != "new-secret-2" || len(parsed.PreviousSecrets) != 2 || parsed.PreviousSecrets[0] != "old-c" {
		t.Fatalf("parsed = %+v", parsed)
	}
}

func TestKeyAndRotateCommands(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config", "app.toml")

	// --show prints a 64-hex key without creating the file.
	out, err := runTestCommand(t, keyCommand{defaultPath: path}, "--show")
	if err != nil {
		t.Fatalf("crypt:key --show: %v", err)
	}
	if len(strings.TrimSpace(out)) != 64 {
		t.Fatalf("expected 64-hex key, got %q", out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no file on --show, stat err=%v", err)
	}

	// First crypt:key writes secret.
	if _, err := runTestCommand(t, keyCommand{defaultPath: path}); err != nil {
		t.Fatalf("crypt:key: %v", err)
	}
	first, _, err := readAppSecretFile(path)
	if err != nil || len(first.Secret) != 64 {
		t.Fatalf("first secret invalid: %+v err=%v", first, err)
	}

	// Second crypt:key without --force refuses overwrite.
	if _, err := runTestCommand(t, keyCommand{defaultPath: path}); err == nil {
		t.Fatal("expected error when overwriting existing secret without --force")
	}

	// Encrypt something with the first key.
	c1, err := New(first.Secret)
	if err != nil {
		t.Fatalf("New(first): %v", err)
	}
	token, err := c1.Encrypt("rotate-me")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	// Rotate twice with --keep 2.
	if _, err := runTestCommand(t, rotateCommand{defaultPath: path}, "--keep", "2"); err != nil {
		t.Fatalf("crypt:rotate #1: %v", err)
	}
	rot1, _, err := readAppSecretFile(path)
	if err != nil {
		t.Fatalf("read rot1: %v", err)
	}
	if rot1.Secret == first.Secret || len(rot1.PreviousSecrets) != 1 || rot1.PreviousSecrets[0] != first.Secret {
		t.Fatalf("rot1 = %+v", rot1)
	}

	// Cipher initialized from rotated file still decrypts token from first key!
	c2, err := New(rot1.Secret, rot1.PreviousSecrets...)
	if err != nil {
		t.Fatalf("New(rot1): %v", err)
	}
	plain, err := c2.Decrypt(token)
	if err != nil || plain != "rotate-me" {
		t.Fatalf("Decrypt after rotation = %q, err=%v", plain, err)
	}

	if _, err := runTestCommand(t, rotateCommand{defaultPath: path}, "--keep", "2"); err != nil {
		t.Fatalf("crypt:rotate #2: %v", err)
	}
	if _, err := runTestCommand(t, rotateCommand{defaultPath: path}, "--keep", "2"); err != nil {
		t.Fatalf("crypt:rotate #3: %v", err)
	}
	rot3, _, err := readAppSecretFile(path)
	if err != nil {
		t.Fatalf("read rot3: %v", err)
	}
	if len(rot3.PreviousSecrets) != 2 {
		t.Fatalf("expected --keep 2 to cap previous_secrets, got %d", len(rot3.PreviousSecrets))
	}
}
