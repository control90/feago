// internal/ts.go
package internal

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// roblox-ts source extensions, mirroring @roblox-ts/path-translator constants.
const (
	tsExt   = ".ts"
	tsxExt  = ".tsx"
	dtsExt  = ".d.ts"
	luauExt = ".luau"
	luaExt  = ".lua"
)

const maxExtendsDepth = 10

// TSProject describes a roblox-ts layout: TypeScript lives under RootDir,
// rbxtsc emits Luau into OutDir, and Rojo has to point at OutDir.
type TSProject struct {
	ConfigPath string // abs path to the tsconfig that was read
	ConfigName string // as given on the command line / detected, for messages
	RootDir    string // abs compilerOptions.rootDir
	OutDir     string // abs compilerOptions.outDir
	Ext        string // emitted extension: ".luau" or ".lua"
}

type tsconfigRaw struct {
	Extends         string `json:"extends"`
	CompilerOptions struct {
		RootDir  string   `json:"rootDir"`
		RootDirs []string `json:"rootDirs"`
		OutDir   string   `json:"outDir"`
	} `json:"compilerOptions"`
	RBXTS *struct {
		Luau *bool `json:"luau"`
	} `json:"rbxts"`
}

// ResolveTSProject decides whether this build is a roblox-ts build and, if so,
// where the compiler reads from and writes to.
//
// ts mode is on when a tsconfig is found next to the Rojo project file, or when
// --ts / --tsconfig is passed. --no-ts turns it off regardless.
func ResolveTSProject(projectDir string, flags map[string]string) (*TSProject, error) {
	if flags["ts"] == "false" {
		return nil, nil
	}

	configName := "tsconfig.json"
	explicit := false
	if v, ok := flags["tsconfig"]; ok && v != "" && v != "true" {
		configName = v
		explicit = true
	}
	forced := flags["ts"] == "true"

	configPath := configName
	if !filepath.IsAbs(configPath) {
		configPath = filepath.Join(projectDir, configName)
	}

	raw, err := readTSConfigChain(configPath, 0)
	if err != nil {
		if os.IsNotExist(err) {
			if explicit {
				return nil, fmt.Errorf("tsconfig not found: %s\n  %s", configName, Dim(SymDot+" Check the path, or drop --tsconfig"))
			}
			if forced {
				// --ts with no tsconfig: assume the conventional layout.
				return &TSProject{
					ConfigName: configName,
					RootDir:    filepath.Join(projectDir, "src"),
					OutDir:     filepath.Join(projectDir, "out"),
					Ext:        luauExt,
				}, nil
			}
			return nil, nil
		}
		return nil, err
	}

	ts := &TSProject{
		ConfigPath: configPath,
		ConfigName: configName,
		Ext:        luauExt,
	}

	rootDir := raw.CompilerOptions.RootDir
	if rootDir == "" && len(raw.CompilerOptions.RootDirs) > 0 {
		rootDir = raw.CompilerOptions.RootDirs[0]
	}
	if rootDir == "" {
		rootDir = "src"
	}
	outDir := raw.CompilerOptions.OutDir
	if outDir == "" {
		outDir = "out"
	}

	configDir := filepath.Dir(configPath)
	ts.RootDir = absFrom(configDir, rootDir)
	ts.OutDir = absFrom(configDir, outDir)

	if raw.RBXTS != nil && raw.RBXTS.Luau != nil && !*raw.RBXTS.Luau {
		ts.Ext = luaExt
	}
	if flags["lua"] == "true" {
		ts.Ext = luaExt
	}
	if v, ok := flags["out"]; ok && v != "" && v != "true" {
		ts.OutDir = absFrom(projectDir, v)
	}

	return ts, nil
}

func absFrom(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

// reads tsconfig at path and merges in whatever a relative `extends` provides.
// Child values win. Package-style extends (e.g. "@rbxts/compiler-types/...")
// is skipped: base configs don't carry project paths.
func readTSConfigChain(path string, depth int) (*tsconfigRaw, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	raw := &tsconfigRaw{}
	if err := json.Unmarshal(stripJSONC(data), raw); err != nil {
		return nil, fmt.Errorf("Failed to parse %s: %w", filepath.Base(path), err)
	}

	if raw.Extends == "" || depth >= maxExtendsDepth {
		return raw, nil
	}
	if !strings.HasPrefix(raw.Extends, ".") && !filepath.IsAbs(raw.Extends) {
		return raw, nil
	}

	parentPath := absFrom(filepath.Dir(path), raw.Extends)
	if filepath.Ext(parentPath) == "" {
		parentPath += ".json"
	}
	parent, err := readTSConfigChain(parentPath, depth+1)
	if err != nil {
		if os.IsNotExist(err) {
			return raw, nil
		}
		return nil, err
	}

	if raw.CompilerOptions.RootDir == "" {
		raw.CompilerOptions.RootDir = parent.CompilerOptions.RootDir
	}
	if len(raw.CompilerOptions.RootDirs) == 0 {
		raw.CompilerOptions.RootDirs = parent.CompilerOptions.RootDirs
	}
	if raw.CompilerOptions.OutDir == "" {
		raw.CompilerOptions.OutDir = parent.CompilerOptions.OutDir
	}
	if raw.RBXTS == nil {
		raw.RBXTS = parent.RBXTS
	}
	return raw, nil
}

// tsconfig is JSONC: line/block comments and trailing commas are legal.
// Replaces comments with spaces so byte offsets in parse errors stay honest.
func stripJSONC(data []byte) []byte {
	out := make([]byte, 0, len(data))
	inString := false
	for i := 0; i < len(data); i++ {
		c := data[i]

		if inString {
			out = append(out, c)
			if c == '\\' && i+1 < len(data) {
				i++
				out = append(out, data[i])
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}

		switch {
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			if i < len(data) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
				if data[i] == '\n' {
					out = append(out, '\n')
				}
				i++
			}
			i++
		default:
			out = append(out, c)
		}
	}
	return stripTrailingCommas(out)
}

func stripTrailingCommas(data []byte) []byte {
	out := make([]byte, 0, len(data))
	inString := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inString {
			out = append(out, c)
			if c == '\\' && i+1 < len(data) {
				i++
				out = append(out, data[i])
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			out = append(out, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(data) && isJSONSpace(data[j]) {
				j++
			}
			if j < len(data) && (data[j] == '}' || data[j] == ']') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

func isJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// IsCompilable reports whether rbxtsc compiles this file (so its Rojo path has
// to be rewritten to OutDir), mirroring roblox-ts' isCompilableFile.
func isCompilableTS(base string) bool {
	if strings.HasSuffix(base, dtsExt) {
		return false
	}
	return strings.HasSuffix(base, tsExt) || strings.HasSuffix(base, tsxExt)
}

// EmitPath maps a source file to the path rbxtsc will emit, following
// @roblox-ts/path-translator: the last .ts/.tsx extension becomes .luau and a
// file stem of `index` becomes `init`. Sub-extensions (.server, .client) and
// files rbxtsc only copies (.luau, .json) keep their names.
func (ts *TSProject) EmitPath(sourcePath string) string {
	rel, err := filepath.Rel(ts.RootDir, sourcePath)
	if err != nil {
		return sourcePath
	}

	dir, base := filepath.Split(rel)
	parts := strings.Split(base, ".")
	stem := parts[0]
	exts := parts[1:]

	if isCompilableTS(base) && len(exts) > 0 {
		exts = exts[:len(exts)-1]
		if stem == "index" {
			stem = "init"
		}
		exts = append(exts, strings.TrimPrefix(ts.Ext, "."))
	}

	name := stem
	if len(exts) > 0 {
		name += "." + strings.Join(exts, ".")
	}
	return filepath.Join(ts.OutDir, dir, name)
}
