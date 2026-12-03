// internal/init.go
package internal

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

//go:embed all:templates
var templatesFS embed.FS

func InitCommand(flags map[string]string, values []string) error {
	targetDir := "."
	if len(values) > 0 {
		targetDir = values[0]
	}

	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absTarget, 0755); err != nil {
		return err
	}

	force := flags["force"] == "true"
	projectCreated := false
	created := 0

	// --ts scaffolds a roblox-ts project: tsconfig, package.json, .ts sources
	templateRoot := "templates/luau"
	flavor := "Luau"
	if flags["ts"] == "true" {
		templateRoot = "templates/ts"
		flavor = "roblox-ts"
	}

	name := filepath.Base(absTarget)
	displayTarget := targetDir
	if displayTarget == "." {
		displayTarget = name
	}
	fmt.Fprintf(os.Stdout, "%s %s %s\n", BoldYellow("feago"), Yellow(Version), Dim(fmt.Sprintf("%s Initializing %s project", SymDot, flavor)))
	fmt.Fprintf(os.Stdout, "%s %s\n", Blue(SymInfo), displayTarget)

	err = fs.WalkDir(templatesFS, templateRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == templateRoot {
			return nil
		}

		rel := strings.TrimPrefix(p, templateRoot+"/")
		dst := filepath.Join(absTarget, filepath.FromSlash(rel))

		if d.IsDir() {
			return os.MkdirAll(dst, 0755)
		}

		if _, err := os.Stat(dst); err == nil && !force {
			fmt.Fprintf(os.Stdout, "  %s %s %s\n", Dim(SymDot), rel, Dim("(Exists)"))
			return nil
		}

		data, err := fs.ReadFile(templatesFS, path.Clean(p))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0644); err != nil {
			return err
		}
		if rel == "default.project.json" {
			projectCreated = true
		}
		created++
		fmt.Fprintf(os.Stdout, "  %s %s\n", Dim(SymOK), rel)
		return nil
	})

	if err != nil {
		return err
	}

	if projectCreated {
		projectPath := filepath.Join(absTarget, "default.project.json")
		raw, err := os.ReadFile(projectPath)
		if err != nil {
			return err
		}
		var pf RojoProjectFile
		if err := json.Unmarshal(raw, &pf); err != nil {
			return err
		}
		pf.Name = filepath.Base(absTarget)
		out, err := json.MarshalIndent(pf, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(projectPath, append(out, '\n'), 0644); err != nil {
			return err
		}
	}

	if flags["ts"] == "true" {
		if err := setPackageName(filepath.Join(absTarget, "package.json"), name); err != nil {
			return err
		}
	}

	opts, err := buildOptionsFrom(absTarget, flags, nil)
	if err != nil {
		return err
	}
	opts.ProjectFile = "default.project.json"
	opts.Quiet = true

	res, err := Build(*opts)
	if err != nil {
		return err
	}

	featuresLabel := "feature"
	if len(res.Features) > 1 {
		featuresLabel = "features"
	}
	count := Dim(fmt.Sprintf("%s %d files %s %d %s", SymDot, created, SymDot, len(res.Features), featuresLabel))
	fmt.Fprintf(os.Stdout, "%s %s\n\n", Green(SymOK+" Initialized"), count)
	if flags["ts"] == "true" {
		fmt.Fprintf(os.Stdout, "%s\n", Dim("■ Run `npm install` to install roblox-ts"))
		fmt.Fprintf(os.Stdout, "%s\n", Dim("■ Run `feago build && rbxtsc` for a one-off build"))
		fmt.Fprintf(os.Stdout, "%s\n", Dim("■ Run `feago watch` and `rbxtsc -w` side by side for live sync"))
		return nil
	}
	fmt.Fprintf(os.Stdout, "%s\n", Dim("■ Run `feago build` to regenerate"))
	fmt.Fprintf(os.Stdout, "%s\n", Dim("■ Run `feago watch` for live sync"))
	return nil
}

// npm names are lowercase and URL-safe, so the folder name gets slugged.
func setPackageName(path, name string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	slug := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		default:
			return '-'
		}
	}, name)
	slug = strings.Trim(slug, "-._")
	if slug == "" {
		return nil
	}

	// textual swap keeps the template's key order and formatting intact
	updated := strings.Replace(string(raw), `"name": "game"`, fmt.Sprintf(`"name": %q`, slug), 1)
	if updated == string(raw) {
		return nil
	}
	return os.WriteFile(path, []byte(updated), 0644)
}
