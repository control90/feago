// internal/build.go
package internal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	luauDirectiveRe = regexp.MustCompile(`^--@load:(\S*)\s*$`)
	tsDirectiveRe   = regexp.MustCompile(`^//\s*@load:(\S*)\s*$`)
	luauBlockOpenRe = regexp.MustCompile(`^--\[(=*)\[`)
)

const directiveScanLimit = 4096

var validRealms = map[string]string{
	"server":  "Server",
	"client":  "Client",
	"preload": "Preload",
	"shared":  "Shared",
}

// managedKeys are the only top-level fields feago writes. Everything else in
// the project file (globIgnorePaths, servePlaceIds, servePort, ...) is carried
// through verbatim, in its original position.
var managedKeys = []string{"name", "tree", "emitLegacyScripts"}

type RojoProjectFile struct {
	Name              string         `json:"name"`
	Tree              map[string]any `json:"tree"`
	EmitLegacyScripts *bool          `json:"emitLegacyScripts,omitempty"`

	// rest holds untouched top-level keys; order is the key order the file was
	// read in, so a rewrite does not shuffle it.
	rest  map[string]json.RawMessage
	order []string
}

func (p *RojoProjectFile) marshal() ([]byte, error) {
	values := map[string]json.RawMessage{}
	for k, v := range p.rest {
		// verbatim: reformatting a setting feago does not own is churn
		values[k] = v
	}

	name, err := json.Marshal(p.Name)
	if err != nil {
		return nil, err
	}
	values["name"] = name

	tree, err := json.MarshalIndent(p.Tree, "  ", "  ")
	if err != nil {
		return nil, err
	}
	values["tree"] = tree

	if p.EmitLegacyScripts != nil {
		emit, err := json.Marshal(*p.EmitLegacyScripts)
		if err != nil {
			return nil, err
		}
		values["emitLegacyScripts"] = emit
	} else {
		delete(values, "emitLegacyScripts")
	}

	keys := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, k := range p.order {
		if _, ok := values[k]; ok && !seen[k] {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	// keys the file did not have yet land in feago's canonical order
	for _, k := range managedKeys {
		if _, ok := values[k]; ok && !seen[k] {
			keys = append(keys, k)
			seen[k] = true
		}
	}

	var buf bytes.Buffer
	buf.WriteString("{\n")
	for i, k := range keys {
		key, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&buf, "  %s: %s", key, values[k])
		if i < len(keys)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("}\n")
	return buf.Bytes(), nil
}

// records the top-level key order of a project file.
func topLevelKeyOrder(raw []byte) ([]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, nil
	}

	var order []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("unexpected token %v in project file", tok)
		}
		order = append(order, key)

		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, err
		}
	}
	return order, nil
}

type serviceTarget struct {
	Service   string
	Subfolder string
}

var serviceTargets = map[string]serviceTarget{
	"Server":  {Service: "ServerScriptService"},
	"Client":  {Service: "ReplicatedStorage", Subfolder: "Client"},
	"Shared":  {Service: "ReplicatedStorage", Subfolder: "Shared"},
	"Preload": {Service: "ReplicatedFirst"},
}

type sourceFile struct {
	Realm   string
	Feature string
	SubDirs []string
	Name    string
	// FullPath is the file on disk under the source dir. EmitPath is what Rojo
	// is pointed at: the same file in Luau projects, the rbxtsc output in
	// roblox-ts projects.
	FullPath string
	EmitPath string
	IsInit   bool
}

// emitPath is where Rojo should look; falls back to the source file for plain
// Luau projects.
func (f sourceFile) emitPath() string {
	if f.EmitPath != "" {
		return f.EmitPath
	}
	return f.FullPath
}

type BuildResult struct {
	Files    int
	Changed  bool
	Features []string
	Warnings int
}

var buildWarnings int

// BuildOptions is everything a build needs; TS is nil for plain Luau projects.
type BuildOptions struct {
	WD          string
	SourceDir   string
	ProjectFile string
	Quiet       bool
	TS          *TSProject
}

func BuildCommand(flags map[string]string, values []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}

	opts, err := buildOptionsFrom(wd, flags, values)
	if err != nil {
		return err
	}

	_, err = Build(*opts)
	return err
}

// resolves the project file, roblox-ts mode and source dir from CLI input.
// Shared by `build` and `watch` so both agree on what they are looking at.
func buildOptionsFrom(wd string, flags map[string]string, values []string) (*BuildOptions, error) {
	rojoProjectFile := "default.project.json"
	if project, ok := flags["project"]; ok && project != "" && project != "true" {
		rojoProjectFile = project
	}

	projectDir := filepath.Dir(filepath.Join(wd, rojoProjectFile))

	ts, err := ResolveTSProject(projectDir, flags)
	if err != nil {
		return nil, err
	}

	sourceDir := ""
	if len(values) > 0 {
		sourceDir = values[0]
	}
	if sourceDir == "" {
		if ts != nil {
			// follow compilerOptions.rootDir rather than guessing src/
			if rel, err := filepath.Rel(wd, ts.RootDir); err == nil && !strings.HasPrefix(rel, "..") {
				sourceDir = rel
			} else {
				sourceDir = ts.RootDir
			}
		} else {
			sourceDir = "src"
		}
	}

	return &BuildOptions{
		WD:          wd,
		SourceDir:   sourceDir,
		ProjectFile: rojoProjectFile,
		TS:          ts,
	}, nil
}

func Build(opts BuildOptions) (*BuildResult, error) {
	wd, sourceDir, rojoProjectFile, quiet := opts.WD, opts.SourceDir, opts.ProjectFile, opts.Quiet

	buildWarnings = 0
	if !quiet {
		mode := ""
		if opts.TS != nil {
			mode = fmt.Sprintf(" %s roblox-ts %s %s", SymDot, SymInfo, tsOutLabel(opts.TS, wd))
		}
		fmt.Fprintf(os.Stdout, "%s %s %s\n",
			BoldYellow("feago"), Yellow(Version),
			Dim(fmt.Sprintf("%s Building %s %s %s%s", SymDot, sourceDir, SymInfo, rojoProjectFile, mode)),
		)
	}
	projectPath := filepath.Join(wd, rojoProjectFile)
	projectDir := filepath.Dir(projectPath)
	sourcePath := resolveSourceDir(sourceDir, wd, projectDir)

	project, raw, err := loadProject(projectPath, rojoProjectFile, wd)
	if err != nil {
		return nil, err
	}

	files, err := collectSourceFiles(sourcePath, sourceDir, projectDir, opts.TS)
	if err != nil {
		return nil, err
	}

	if opts.TS != nil && !quiet {
		if info, err := os.Stat(opts.TS.OutDir); err != nil || !info.IsDir() {
			fmt.Fprintf(os.Stdout, "  %s %s\n", Blue(SymInfo),
				Dim(fmt.Sprintf("%s does not exist yet %s run `rbxtsc` before `rojo serve`", tsOutLabel(opts.TS, wd), SymDot)))
		}
	}

	emitLegacy := false
	project.EmitLegacyScripts = &emitLegacy

	if project.Tree == nil {
		project.Tree = map[string]any{}
	}
	resetManagedSubtrees(project.Tree)
	populateTree(project.Tree, files, projectDir, sourcePath)

	changed, err := writeIfChanged(projectPath, project, raw)
	if err != nil {
		return nil, err
	}

	featureSet := map[string]struct{}{}
	for _, f := range files {
		featureSet[f.Feature] = struct{}{}
	}
	features := make([]string, 0, len(featureSet))
	for k := range featureSet {
		features = append(features, k)
	}
	sort.Strings(features)

	res := &BuildResult{Files: len(files), Changed: changed, Features: features, Warnings: buildWarnings}

	if quiet {
		return res, nil
	}

	featuresLabel := "feature"
	if len(features) > 1 {
		featuresLabel = "features"
	}

	count := Dim(fmt.Sprintf("%s %d files %s %d %s", SymDot, len(files), SymDot, len(features), featuresLabel))
	verb := Green(SymOK + " Built")
	if !changed {
		verb = Dim(SymDot + " Unchanged")
	}
	if buildWarnings > 0 {
		fmt.Fprintln(os.Stdout)
	}
	fmt.Fprintf(os.Stdout, "%s %s\n", verb, count)
	if len(features) > 0 {
		fmt.Fprintf(os.Stdout, "  %s  %s\n", Dim("Features"), formatFeatures(features))
	}
	return res, nil
}

func tsOutLabel(ts *TSProject, wd string) string {
	if rel, err := filepath.Rel(wd, ts.OutDir); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(ts.OutDir)
}

func formatFeatures(features []string) string {
	parts := make([]string, len(features))
	for i, f := range features {
		parts[i] = Bold(f)
	}
	return strings.Join(parts, Dim(", "))
}

// tries wd-relative first (shell convention), then project-relative
// buuut still returns wd-relative if neither exists so the caller's "not found" error stays useful.
func resolveSourceDir(sourceDir, wd, projectDir string) string {
	if filepath.IsAbs(sourceDir) {
		return sourceDir
	}
	wdRel := filepath.Join(wd, sourceDir)
	if info, err := os.Stat(wdRel); err == nil && info.IsDir() {
		return wdRel
	}
	projRel := filepath.Join(projectDir, sourceDir)
	if info, err := os.Stat(projRel); err == nil && info.IsDir() {
		return projRel
	}
	return wdRel
}

func loadProject(projectPath, name, wd string) (*RojoProjectFile, []byte, error) {
	raw, err := os.ReadFile(projectPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("Project file not found: %s\n  %s", name, Dim(SymDot+" Create one, or pass --project <file>"))
		}
		return nil, nil, err
	}

	project := &RojoProjectFile{}
	if err := json.Unmarshal(raw, project); err != nil {
		return nil, nil, err
	}

	// keep every top-level key feago does not manage, so settings like
	// globIgnorePaths and servePlaceIds survive a rewrite
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, nil, err
	}
	for _, k := range managedKeys {
		delete(all, k)
	}
	project.rest = all

	order, err := topLevelKeyOrder(raw)
	if err != nil {
		return nil, nil, err
	}
	project.order = order

	return project, raw, nil
}

func collectSourceFiles(sourcePath, sourceDir, projectDir string, ts *TSProject) ([]sourceFile, error) {
	entries, err := os.ReadDir(sourcePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("Source directory not found: %s\n  %s", sourceDir, Dim(SymDot+" Create it, or pass `feago build <dir>`"))
		}
		return nil, err
	}

	sidecarCache := map[string]string{}

	var files []sourceFile
	for _, entry := range entries {
		if !entry.Type().IsDir() {
			continue
		}
		feature := entry.Name()
		featurePath := filepath.Join(sourcePath, feature)

		err := filepath.WalkDir(featurePath, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				// an outDir nested inside the source tree is compiler output, not source
				if ts != nil && sameDir(path, ts.OutDir) {
					return fs.SkipDir
				}
				return nil
			}

			base := filepath.Base(path)
			if base == ".feago" {
				return nil
			}
			if !isSourceFile(base, ts) {
				return nil
			}

			rel, _ := filepath.Rel(featurePath, path)
			subDirs := splitSubDirs(filepath.Dir(rel))

			folderRealm := resolveFolderRealm(filepath.Dir(path), featurePath, sidecarCache)

			realm, err := classify(path, base, folderRealm)
			if err != nil {
				return err
			}

			name := stripScriptSuffix(base)
			emitPath := path
			if ts != nil {
				emitPath = ts.EmitPath(path)
				// index.ts emits init.luau, so it owns its folder like init.luau does
				if isCompilableTS(base) && name == "index" {
					name = "init"
				}
			}
			files = append(files, sourceFile{
				Realm:    realm,
				Feature:  feature,
				SubDirs:  subDirs,
				Name:     name,
				FullPath: path,
				EmitPath: emitPath,
				IsInit:   name == "init",
			})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// isSourceFile reports whether feago should place this file in the Rojo tree.
// In roblox-ts projects that also covers .ts/.tsx, plus the .luau files rbxtsc
// copies into outDir untouched.
func isSourceFile(base string, ts *TSProject) bool {
	if strings.HasSuffix(base, luauExt) {
		return true
	}
	if ts == nil {
		return false
	}
	return isCompilableTS(base)
}

func isTSFile(base string) bool {
	return strings.HasSuffix(base, tsExt) || strings.HasSuffix(base, tsxExt)
}

func sameDir(a, b string) bool {
	if b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// scriptSubExt returns the Rojo script-type sub-extension of a filename
// (`.server`, `.client`) or "" for a plain module, whatever the language
// extension is: Combat.server.luau and Combat.server.ts both yield ".server".
func scriptSubExt(base string) string {
	parts := strings.Split(base, ".")
	if len(parts) < 3 {
		return ""
	}
	switch parts[len(parts)-2] {
	case "server":
		return ".server"
	case "client":
		return ".client"
	}
	return ""
}

func classify(path, filename, folderRealm string) (string, error) {
	directive, err := scanDirective(path, isTSFile(filename))
	if err != nil {
		return "", err
	}

	switch scriptSubExt(filename) {
	case ".server":
		if directive != "" && directive != "server" {
			warnDirective(path, directive, "Filename suffix `.server` takes precedence")
		}
		return "Server", nil
	case ".client":
		if directive == "preload" {
			return "Preload", nil
		}
		if directive != "" && directive != "client" && directive != "preload" {
			warnDirective(path, directive, "Filename suffix `.client` takes precedence")
		}
		return "Client", nil
	}

	if directive != "" {
		if realm, ok := validRealms[directive]; ok {
			return realm, nil
		}
		warnDirective(path, directive, "Expected one of: server, client, preload, shared")
	}
	if folderRealm != "" {
		return folderRealm, nil
	}
	return "Shared", nil
}

func warnDirective(path, value, hint string) {
	buildWarnings++
	label := value
	if label == "" {
		label = "<empty>"
	}
	display := path
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, path); err == nil {
			display = rel
		}
	}
	marker := "--@load:"
	if isTSFile(path) {
		marker = "// @load:"
	}
	fmt.Fprintf(os.Stderr, "%s Unknown directive `%s%s` in %s\n  %s\n",
		Yellow(SymWarn+" Warn"), marker, label, display, Dim(SymDot+" "+hint))
}

// reads up to directiveScanLimit bytes from path and looks for a load directive
// before any code: `--@load:<realm>` in Luau, `// @load:<realm>` in TypeScript.
// Comments ahead of it are skipped, block comments included, so a license
// header does not hide the directive. Returns "" if absent or invalid.
func scanDirective(path string, isTS bool) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, directiveScanLimit))
	if err != nil {
		return "", err
	}

	re, lineComment := luauDirectiveRe, "--"
	if isTS {
		re, lineComment = tsDirectiveRe, "//"
	}

	rest := string(data)
	closer := "" // set while inside a block comment

	for rest != "" {
		var chunk string
		chunk, rest, _ = strings.Cut(rest, "\n")

		for {
			chunk = strings.TrimSpace(chunk)

			if closer != "" {
				i := strings.Index(chunk, closer)
				if i < 0 {
					break // block comment continues on the next line
				}
				chunk = chunk[i+len(closer):]
				closer = ""
				continue
			}

			if chunk == "" {
				break
			}
			if m := re.FindStringSubmatch(chunk); m != nil {
				return m[1], nil
			}
			if n, end := blockCommentOpen(chunk, isTS); n > 0 {
				chunk, closer = chunk[n:], end
				continue
			}
			if strings.HasPrefix(chunk, lineComment) {
				break // ordinary comment line, keep looking
			}
			return "", nil // real code before any directive
		}
	}
	return "", nil
}

// blockCommentOpen returns the length of a block-comment opener at the start of
// s and the delimiter that closes it, or 0 when s does not open one. Luau long
// brackets of any level are handled: --[[ ]], --[==[ ]==].
func blockCommentOpen(s string, isTS bool) (int, string) {
	if isTS {
		if strings.HasPrefix(s, "/*") {
			return 2, "*/"
		}
		return 0, ""
	}
	if m := luauBlockOpenRe.FindStringSubmatch(s); m != nil {
		return len(m[0]), "]" + m[1] + "]"
	}
	return 0, ""
}

// walks from root down to dir, returning realm from
// nearest ancestor `.feago` sidecar; uses cache too.
func resolveFolderRealm(dir, root string, cache map[string]string) string {
	if !strings.HasPrefix(dir, root) {
		return ""
	}
	if cached, ok := cache[dir]; ok {
		return cached
	}
	realm := ""
	if sidecar, ok := readSidecar(dir); ok {
		realm = sidecar
	} else if dir != root {
		parent := filepath.Dir(dir)
		realm = resolveFolderRealm(parent, root, cache)
	}
	cache[dir] = realm
	return realm
}

func readSidecar(dir string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(dir, ".feago"))
	if err != nil {
		return "", false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(key) != "realm" {
			continue
		}
		v := strings.ToLower(strings.TrimSpace(value))
		if realm, ok := validRealms[v]; ok {
			return realm, true
		}
		buildWarnings++
		fmt.Fprintf(os.Stderr, "%s Unknown realm %q in %s\n", Yellow(SymWarn+" Warn"), v, filepath.Join(dir, ".feago"))
		return "", false
	}
	return "", false
}

func splitSubDirs(dir string) []string {
	if dir == "." || dir == "" {
		return nil
	}
	return strings.Split(dir, string(filepath.Separator))
}

func stripScriptSuffix(base string) string {
	name := strings.TrimSuffix(base, filepath.Ext(base))
	name = strings.TrimSuffix(name, ".client")
	name = strings.TrimSuffix(name, ".server")
	return name
}

// clears owned subtrees so populateTree can refill from src/.
func resetManagedSubtrees(tree map[string]any) {
	for _, target := range serviceTargets {
		svc, ok := tree[target.Service].(map[string]any)
		if !ok {
			continue
		}
		if target.Subfolder == "" {
			clearChildren(svc)
		} else if sub, ok := svc[target.Subfolder].(map[string]any); ok {
			clearChildren(sub)
		}
	}
}

func clearChildren(node map[string]any) {
	for key := range node {
		if !strings.HasPrefix(key, "$") {
			delete(node, key)
		}
	}
}

func populateTree(tree map[string]any, files []sourceFile, projectDir, sourcePath string) {
	initDirs := map[string]bool{}
	for _, f := range files {
		if f.IsInit {
			initDirs[filepath.Dir(f.FullPath)] = true
		}
	}

	for _, f := range files {
		if f.IsInit {
			continue
		}
		if insideInitDir(f.FullPath, sourcePath, initDirs) {
			continue
		}
		target := serviceTargets[f.Realm]

		service := folder(tree, target.Service, target.Service)
		parent := service
		if target.Subfolder != "" {
			parent = folder(service, target.Subfolder, "Folder")
		}

		featureNode := folder(parent, f.Feature, "Folder")

		current := featureNode
		for _, part := range f.SubDirs {
			current = folder(current, part, "Folder")
		}

		relPath, err := filepath.Rel(projectDir, f.emitPath())
		if err != nil {
			relPath = f.emitPath()
		}
		current[f.Name] = map[string]any{"$path": filepath.ToSlash(relPath)}
	}

	for _, f := range files {
		if !f.IsInit {
			continue
		}
		if nestedUnderInitDir(f.FullPath, sourcePath, initDirs) {
			continue
		}
		handleInitFile(tree, f, projectDir)
	}
}

func insideInitDir(filePath, sourcePath string, initDirs map[string]bool) bool {
	dir := filepath.Dir(filePath)
	for {
		if initDirs[dir] {
			return true
		}
		if dir == sourcePath || !strings.HasPrefix(dir, sourcePath) {
			return false
		}
		dir = filepath.Dir(dir)
	}
}

func nestedUnderInitDir(initPath, sourcePath string, initDirs map[string]bool) bool {
	dir := filepath.Dir(filepath.Dir(initPath))
	for {
		if initDirs[dir] {
			return true
		}
		if dir == sourcePath || !strings.HasPrefix(dir, sourcePath) {
			return false
		}
		dir = filepath.Dir(dir)
	}
}

func handleInitFile(tree map[string]any, f sourceFile, projectDir string) {
	target := serviceTargets[f.Realm]

	service := folder(tree, target.Service, target.Service)
	parent := service
	if target.Subfolder != "" {
		parent = folder(service, target.Subfolder, "Folder")
	}

	node := folder(parent, f.Feature, "Folder")
	for _, part := range f.SubDirs {
		node = folder(node, part, "Folder")
	}

	dir := filepath.Dir(f.emitPath())
	relDir, err := filepath.Rel(projectDir, dir)
	if err != nil {
		relDir = dir
	}
	node["$path"] = filepath.ToSlash(relDir)
	delete(node, "$className")
}

// returns the child map under key, creating it as className if missing
func folder(parent map[string]any, key, className string) map[string]any {
	node, ok := parent[key].(map[string]any)
	if !ok {
		node = map[string]any{}
		parent[key] = node
	}
	if className != "" {
		node["$className"] = className
	}
	return node
}

func writeIfChanged(projectPath string, project *RojoProjectFile, original []byte) (bool, error) {
	data, err := project.marshal()
	if err != nil {
		return false, err
	}

	if bytes.Equal(data, original) {
		return false, nil
	}
	if err := os.WriteFile(projectPath, data, 0644); err != nil {
		return false, err
	}
	return true, nil
}
