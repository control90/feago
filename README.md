<div align="left">

# feago

**Feature-first Rojo project generator for Roblox.**

![GitHub License](https://img.shields.io/github/license/control90/feago?style=flat-square)
![GitHub Actions Workflow Status](https://img.shields.io/github/actions/workflow/status/control90/feago/ci.yml?style=flat-square)
![Latest Release](https://img.shields.io/github/v/release/control90/feago?style=flat-square)
![Go Version](https://img.shields.io/github/go-mod/go-version/control90/feago?style=flat-square)

</div>

![feago demo](.github/assets/demo.gif)

## Why feago

Realm-first layouts (`src/server/`, `src/client/`, `src/shared/`) scatter one feature across three folders. Open a feature, jump three places.

feago lets you keep everything for a feature in its own folder, mixed realms and all, and works out the Rojo project file from there. Luau and [roblox-ts](#roblox-ts) both work.

## Quickstart

```sh
rokit add control90/feago
feago init && feago watch
```

roblox-ts:

```sh
rokit add control90/feago
feago init --ts && npm install
feago watch        # and `rbxtsc -w` in another shell
```

## Install

**Rokit** (per-project, recommended):

```sh
rokit add control90/feago
```

**Prebuilt binary:** [releases page](https://github.com/control90/feago/releases).

## How realm gets decided

For each source file, feago checks in order, stopping at the first match:

1. Filename suffix, same as Rojo: `*.server.luau`, `*.client.luau` (`*.server.ts`, `*.client.ts` in roblox-ts).
2. First-line directive: `--@load:server`, `--@load:client`, `--@load:shared`, `--@load:preload` (`// @load:server` and friends in TypeScript).
3. Closest `.feago` folder config walking up the tree.
4. Default: shared.

> [!IMPORTANT]
> A directive beats the filename suffix. `*.client.luau` with `--@load:preload` on the first line maps to preload (`ReplicatedFirst`), not client.

Realms map to services:

| Realm   | Rojo destination                |
|---------|---------------------------------|
| Server  | `ServerScriptService`           |
| Client  | `ReplicatedStorage/Client`      |
| Shared  | `ReplicatedStorage/Shared`      |
| Preload | `ReplicatedFirst`               |

> [!NOTE]
> These destinations are hardcoded for now. Making them configurable per project is planned.

feago only rewrites `name`, `tree` and `emitLegacyScripts`, and inside the tree only the four destinations above. Every other project setting — `servePlaceIds`, `globIgnorePaths`, `servePort`, anything else — is carried through byte for byte, in place. Services you place yourself, like `Workspace`, are left alone too.

A directive is found through any comments ahead of it, block comments included, so a license header does not change a file's realm:

```lua
--[[
	Copyright (c) 2026
]]

--@load:server
```

### The `.feago` folder config

Drop a `.feago` file into a folder to set the default realm for every source file under it. Per-file suffixes and directives still win.

```ini
# src/inventory/.feago
realm = shared
```

Valid values: `server`, `client`, `shared`, `preload`. Lines starting with `#` are comments.

> [!CAUTION]
> Folder default loses to per-file overrides. A stray `combat.server.luau` inside a folder with `realm = client` still goes to the server.

## roblox-ts

feago reads TypeScript from `rootDir` and points Rojo at the Luau `rbxtsc` emits into `outDir`, so the project file exists *before* the compiler runs. That ordering matters: `rbxtsc` reads the Rojo project while compiling and errors on an import whose module isn't in the tree yet.

```sh
feago init --ts && npm install
feago build && rbxtsc
```

For live sync, run both watchers:

```sh
feago watch      # project file follows src/
rbxtsc -w        # out/ follows src/
```

roblox-ts mode turns on by itself when a `tsconfig.json` sits next to the project file. `--ts` forces it on, `--no-ts` off.

| In `src/` | `$path` written | Why |
|---|---|---|
| `Combat/Attack.server.ts` | `out/Combat/Attack.server.luau` | suffix survives compilation |
| `Combat/index.ts` | `out/Combat` | `index.ts` emits `init.luau`, so it owns the folder |
| `Combat/Legacy.luau` | `out/Combat/Legacy.luau` | `rbxtsc` copies non-TS files through |
| `Combat/types.d.ts` | — | declarations aren't instances |

Realm comes from the `.ts` source, not the output, so the marker is a comment on the first line:

```ts
// @load:server

export function hit() {}
```

> [!IMPORTANT]
> Keep the `rbxts_include` subtree in your project file. feago only rewrites `ServerScriptService`, `ReplicatedFirst`, and `ReplicatedStorage/{Client,Shared}`, so the runtime library and `node_modules` paths are left alone — `feago init --ts` sets them up for you.

> [!NOTE]
> `rojo serve` wants the paths to exist, so run `rbxtsc` at least once before serving a fresh clone. feago says so when `outDir` is missing.

`rootDir` and `outDir` come from `tsconfig.json` (`extends` is followed for relative paths). Override with `--tsconfig <file>` and `--out <dir>`. Pre-3.0 roblox-ts emitting `.lua` is handled by `rbxts.luau: false` in tsconfig or `--lua`.

## Commands

- **`feago init [dir] [--ts] [--force]`**: scaffold a project
- **`feago build [source] [--project <file>] [--ts|--no-ts] [--tsconfig <file>] [--out <dir>] [--lua]`**: build once
- **`feago watch [source] ...`**: same flags, rebuilds on changes
- **`feago version`**: print version
- **`feago help [command]`**: show help

Run `feago help <command>` for full usage.

## Contributing

Open an [issue](https://github.com/control90/feago/issues) for bugs, ideas, or design discussion before a PR.

Build locally with `go build ./cmd/feago`. There are no tests yet, so if you want to add some, even better.

## License

MIT. See [LICENSE](LICENSE).
