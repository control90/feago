// internal/commands.go
package internal

import (
	"fmt"
	"os"
	"sort"
)

type Command struct {
	Name    string
	Aliases []string
	Summary string
	Usage   string
	Run     func(flags map[string]string, values []string) error
}

var Commands []Command

func init() {
	Commands = []Command{
		{
			Name:    "init",
			Summary: "Initializes a new feature-based feago project",
			Usage: `feago init [dir] [--ts] [--force]

Initializes a new feature-based feago project in dir (default: current
directory). Existing files are preserved unless --force is set.

OPTIONS:
    --ts       Scaffold a roblox-ts project (tsconfig.json, package.json, .ts sources)
    --force    Overwrite existing files`,
			Run: InitCommand,
		},
		{
			Name:    "build",
			Summary: "Generates a Rojo project file from feature folders",
			Usage: `feago build [sourceDir] [--project <file>]

Reads sourceDir and writes the Rojo project file. sourceDir defaults to src/,
or to compilerOptions.rootDir in roblox-ts projects.

roblox-ts mode turns on by itself when a tsconfig.json sits next to the project
file. .ts/.tsx sources are read from rootDir, and the generated $paths point at
the Luau rbxtsc emits into outDir. Realm directives are "// @load:server" in
TypeScript.

OPTIONS:
    --project <file>     Project file to write (default: default.project.json)
    --ts                 Force roblox-ts mode
    --no-ts              Force plain Luau mode
    --tsconfig <file>    tsconfig to read (default: tsconfig.json)
    --out <dir>          Override compilerOptions.outDir
    --lua                Target .lua output instead of .luau`,
			Run: BuildCommand,
		},
		{
			Name:    "watch",
			Aliases: []string{"serve"},
			Summary: "Builds the project, then rebuilds on source changes",
			Usage: `feago watch [sourceDir] [--project <file>]

Builds the project once, then watches sourceDir for file changes and
rebuilds the project file on every change. Stop with Ctrl+C.

In roblox-ts projects .ts/.tsx changes are watched too. Run "rbxtsc -w"
alongside this.

OPTIONS:
    --project <file>     Project file to write (default: default.project.json)
    --ts                 Force roblox-ts mode
    --no-ts              Force plain Luau mode
    --tsconfig <file>    tsconfig to read (default: tsconfig.json)
    --out <dir>          Override compilerOptions.outDir
    --lua                Target .lua output instead of .luau`,
			Run: WatchCommand,
		},
		{
			Name:    "version",
			Summary: "Prints version information",
			Usage:   `feago version    (alias: -V, --version)`,
			Run:     VersionCommand,
		},
		{
			Name:    "help",
			Summary: "Prints this message or the help of the given subcommand",
			Usage:   `feago help [command]`,
			Run:     HelpCommand,
		},
	}
}

func findCommand(name string) *Command {
	for i := range Commands {
		if Commands[i].Name == name {
			return &Commands[i]
		}
		for _, alias := range Commands[i].Aliases {
			if alias == name {
				return &Commands[i]
			}
		}
	}
	return nil
}

func HelpCommand(flags map[string]string, values []string) error {
	if len(values) > 0 {
		name := values[0]
		if cmd := findCommand(name); cmd != nil {
			fmt.Fprintln(os.Stdout, cmd.Summary)
			fmt.Fprintln(os.Stdout)
			fmt.Fprintln(os.Stdout, cmd.Usage)
			return nil
		}
		fmt.Fprintln(os.Stderr, BoldRed(SymErr+" Unknown command:"), name)
		fmt.Fprintln(os.Stderr)
	}

	fmt.Fprintln(os.Stdout, BoldYellow("feago"), Yellow(Version))
	fmt.Fprintln(os.Stdout, "Generates Rojo projects from feature-organized source folders.")
	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, Bold("USAGE:"))
	fmt.Fprintln(os.Stdout, "    feago [OPTIONS] <SUBCOMMAND>")
	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, Bold("OPTIONS:"))
	fmt.Fprintln(os.Stdout, "    -h, --help       Print help information")
	fmt.Fprintln(os.Stdout, "    -V, --version    Print version information")
	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, Bold("SUBCOMMANDS:"))

	names := make([]string, 0, len(Commands))
	width := 0
	for _, c := range Commands {
		names = append(names, c.Name)
		if len(c.Name) > width {
			width = len(c.Name)
		}
	}
	sort.Strings(names)

	for _, n := range names {
		c := findCommand(n)
		fmt.Fprintf(os.Stdout, "    %s    %s\n", Green(padRight(c.Name, width)), c.Summary)
	}

	fmt.Fprintln(os.Stdout)
	fmt.Fprintln(os.Stdout, Dim("Run `feago help <subcommand>` for more information on a specific subcommand."))
	return nil
}

func padRight(s string, n int) string {
	for len(s) < n {
		s += " "
	}
	return s
}
