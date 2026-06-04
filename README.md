# GoRacer

A **static data race detector** for Go concurrent programs, built on SSA intermediate representation. It analyzes Go source code to find data races through call graph construction, goroutine derivation trees, happens-before analysis, and pointer alias analysis.

## Checkers

| Checker | Target | Description |
|---------|--------|-------------|
| `structfield` | Struct fields (`s.field`) | Detects unprotected concurrent access to struct fields, using pointer alias analysis (`ssa.FieldAddr`) |
| `global` | Package-level globals (`var x`) | Detects concurrent read/write races on global variables |
| `anonfunc` | Captured local variables | Detects races on locals captured by `go func(){...}` closures |
| `specific` | Channel / WaitGroup | Detects misuse of channel (send/recv/close) and WaitGroup (Add/Done/Wait) |
| `fatal` | Test API misuse | Detects `testing.Fatal()`/`FailNow()` called outside the test goroutine |

## Architecture

```
GoRacer/
├── cmd/GoRacer/main.go       # Entry point & CLI
├── config/                    # Global configuration & build setup
├── ssabuild/                  # SSA construction (GOPATH & go.mod)
├── analysis/
│   ├── happensbefore/         # Happens-before analysis
│   ├── pointer/               # Pointer analysis (Channel/WaitGroup)
│   └── loop.go               # Loop detection
├── checkers/                  # 6 race detectors
├── instinfo/                  # Instruction info (channel, mutex, waitgroup, etc.)
├── derivationtree/            # Goroutine derivation tree
├── path/                      # Call chain & LCA search
├── util/                      # Utilities
└── tools/                     # Modified golang.org/x/tools
```

### Detection Pipeline

1. **SSA Build** — Load Go program via `go/packages`, generate SSA form
2. **Call Graph** — Build via pointer analysis (`mypointer.Analyze`)
3. **Derivation Tree** — DFS over call graph, converting `go func()` calls into a goroutine hierarchy
4. **Checker Execution** — Each checker analyzes call chains, happens-before ordering, and lock state
5. **Report** — Output bug location, type, and reason to terminal and report file

## Tech Stack

- **Language**: Go 1.17
- **Dependencies**:
  - [GCatch](https://github.com/system-pclub/GCatch)
  - `golang.org/x/tools` (embedded, modified)
  - `golang.org/x/mod` / `golang.org/x/sys`

## Quick Start

### Install

```bash
cd GoRacer/cmd/GoRacer
GO111MODULE=off go install
# Installed to $GOPATH/bin/GoRacer
```

Or use the bundled scripts:

```bash
bash install.sh        # install only
bash install2run.sh    # install & run
```

### Run

```bash
# GOPATH mode
GoRacer -path=/path/to/project/src/target \
        -include=target \
        -checker=structfield:anonfunc:fatal:global:specific

# go.mod mode (Beta)
GoRacer -mod \
        -mod-abs-path=/path/to/project \
        -mod-module-path=/path/to/project \
        -checker=structfield:anonfunc:fatal:global:specific
```

### CLI Flags

| Flag | Description | Default |
|------|-------------|---------|
| `-path` | Full path of the target project | — |
| `-include` | Relative path after `/src/` | — |
| `-checker` | Checkers to run, separated by `:` | `structfield:anonfunc:fatal:global:specific` |
| `-mod` | Use go.mod mode (Beta) | `false` |
| `-mod-module-path` | Module path of the target | — |
| `-mod-abs-path` | Absolute path containing `go.mod` | — |
| `-config-init` | Initialize config for real-world projects | `true` |
| `-call-graph` | Call graph construction method | `pointer` |
| `-exclude` | Directories to ignore, separated by `:` | `vendor` |
| `-compile-error` | Show compilation errors | `true` |
| `-skip` | Skip first N packages | `-1` |
| `-exit` | Exit after Nth package | `9999` |

## Sample Output

```
--- [Checker]: structField
--- [Checker]: global
--- [Checker]: anonfunc
--- [Checker]: specific
--- [Checker]: traditional
--- [Checker]: fatal

Finally, we detect 12 bugs.

----------Bug[1]----------
    Type: Inconsistent Field Protection
    Reason: a field in a structure is sometimes protected by Mutex, but sometimes unprotected.
    Structure: *myStruct    Field: count
    Where it is unprotected:
        Inst at /path/to/file.go:42
    Where it is protected:
        Inst at /path/to/file.go:58    Protected by:[mu]

----------Bug[2]----------
    Type: API-Fatal
    Reason: testing.Fatal()/FailNow() can only be used in test goroutine.
    Location: /path/to/file_test.go:25
```
