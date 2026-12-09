package crypt

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	runacommand "github.com/duxweb/runa/command"
)

type configPathProvider interface {
	ConfigPath(paths ...string) string
}

func defaultAppConfigPath(app any) string {
	if p, ok := app.(configPathProvider); ok && p != nil {
		return p.ConfigPath("app.toml")
	}
	return filepath.Join("config", "app.toml")
}

type keyCommand struct {
	defaultPath string
}

func (keyCommand) Name() string    { return "crypt:key" }
func (keyCommand) Summary() string { return "Generate and write app.secret to config/app.toml" }
func (keyCommand) Flags(flags *runacommand.FlagSet) {
	flags.Bool("show", false, "Print a newly generated key without modifying any file")
	flags.Bool("force", false, "Overwrite an existing non-empty secret in config/app.toml")
	flags.String("file", "", "Target TOML file path (defaults to config/app.toml)")
}

func (cmd keyCommand) Run(_ context.Context, commandCtx *runacommand.Context) error {
	key, err := GenerateKey()
	if err != nil {
		return err
	}
	if commandCtx.Get[bool]("show") {
		return commandCtx.Println(key)
	}
	target := strings.TrimSpace(commandCtx.Get[string]("file"))
	if target == "" {
		target = cmd.defaultPath
	}
	if target == "" {
		target = defaultAppConfigPath(commandCtx.App())
	}
	parsed, _, err := readAppSecretFile(target)
	if err != nil {
		return err
	}
	if strings.TrimSpace(parsed.Secret) != "" && !commandCtx.Get[bool]("force") {
		return fmt.Errorf("crypt: %s already has a secret (use --force to overwrite or crypt:rotate to rotate safely)", target)
	}
	if err := UpdateConfigFile(target, key, nil); err != nil {
		return err
	}
	return commandCtx.Println("Application secret written to", target)
}

type rotateCommand struct {
	defaultPath string
}

func (rotateCommand) Name() string    { return "crypt:rotate" }
func (rotateCommand) Summary() string { return "Rotate app.secret and preserve previous secrets" }
func (rotateCommand) Flags(flags *runacommand.FlagSet) {
	flags.Int("keep", 3, "Maximum number of previous secrets to retain")
	flags.String("file", "", "Target TOML file path (defaults to config/app.toml)")
}

func (cmd rotateCommand) Run(_ context.Context, commandCtx *runacommand.Context) error {
	target := strings.TrimSpace(commandCtx.Get[string]("file"))
	if target == "" {
		target = cmd.defaultPath
	}
	if target == "" {
		target = defaultAppConfigPath(commandCtx.App())
	}
	parsed, _, err := readAppSecretFile(target)
	if err != nil {
		return err
	}
	nextKey, err := GenerateKey()
	if err != nil {
		return err
	}
	keep := commandCtx.Get[int]("keep", 3)
	if keep < 0 {
		keep = 0
	}
	nextPrev := make([]string, 0, keep)
	seen := map[string]struct{}{nextKey: {}}
	addPrev := func(candidate string) {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" || len(nextPrev) >= keep {
			return
		}
		if _, dup := seen[candidate]; dup {
			return
		}
		seen[candidate] = struct{}{}
		nextPrev = append(nextPrev, candidate)
	}
	addPrev(parsed.Secret)
	for _, old := range parsed.PreviousSecrets {
		addPrev(old)
	}
	if err := UpdateConfigFile(target, nextKey, nextPrev); err != nil {
		return err
	}
	return commandCtx.Println(fmt.Sprintf("Application secret rotated in %s (retained %d previous secret(s))", target, len(nextPrev)))
}
