// internal/parse.go
package internal

import "strings"

// flags that never take a value, so `feago build --ts src` keeps src as the
// positional source dir instead of swallowing it.
var boolFlags = map[string]bool{
	"force":   true,
	"ts":      true,
	"lua":     true,
	"help":    true,
	"h":       true,
	"version": true,
	"V":       true,
}

func Parse(args []string) (map[string]string, []string) {
	flags := make(map[string]string)
	values := make([]string, 0)

	for i := 0; i < len(args); i++ {
		arg := args[i]

		if len(arg) == 0 {
			continue
		}

		if arg[0] == '-' {
			key := strings.Trim(arg, "-")
			value := "true"
			if strings.HasPrefix(arg, "--no-") && len(key) > 3 {
				value = "false"
				key = key[3:]
			}

			var next string
			if i+1 < len(args) {
				next = args[i+1]
			}

			if value == "true" && !boolFlags[key] && len(next) != 0 && next[0] != '-' {
				flags[key] = next
				i++
			} else {
				flags[key] = value
			}
		} else {
			values = append(values, arg)
		}
	}

	return flags, values
}
