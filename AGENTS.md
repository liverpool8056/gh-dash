# AGENTS.md

Instructions for working in this repository (`gh-dash` personal fork).

## Default Patch Workflow (`robin-custom`)

- **Fork & remotes**:
  - `origin`: `https://github.com/liverpool8056/gh-dash` (personal fork)
  - `upstream`: `https://github.com/dlvhdr/gh-dash.git` (upstream repository)
- **Always patch on `robin-custom` by default**:
  - Implement every new feature, bugfix, or customization as an individual, self-contained patch commit directly on the `robin-custom` branch.
  - This overrides any global workflow that branches from `main`/`master` and opens a pull request.
  - **Never** commit custom changes to `main` (keep `main` aligned with upstream), and **never** open pull requests against upstream `dlvhdr/gh-dash` unless explicitly requested.
  - **Always base pull requests on `robin-custom`**: Whenever asked to create a PR, always base it on `robin-custom` (target `robin-custom` on `origin`, `liverpool8056/gh-dash`, e.g. `gh pr create --repo liverpool8056/gh-dash --base robin-custom`), never `main` or upstream `dlvhdr/gh-dash` unless explicitly requested.
  - Before starting any change, ensure `robin-custom` is checked out and up to date with `origin/robin-custom`.

## Installed Binary & Upgrade Caveat

- Installed `gh` extension binary: `~/.local/share/gh/extensions/gh-dash/gh-dash` (can be overridden via `GH_DASH_EXT_BIN`).
- **Do not run `gh extension upgrade gh-dash`** — it overwrites the patched binary with an unpatched upstream release.

## Build & Update the Local Binary (`./build-install.sh`)

Run all commands from the repository root.

### Test local/uncommitted changes without creating a git tag

```sh
git checkout robin-custom
./build-install.sh --no-tag
```

### Build, install, tag, and push after committing on `robin-custom`

Use the local HTTP proxy (`http://127.0.0.1:8118`) for Git network operations:

```sh
git checkout robin-custom
./build-install.sh
export https_proxy=http://127.0.0.1:8118 http_proxy=http://127.0.0.1:8118
git push origin robin-custom
git push origin <upstream-tag>-local.<N>   # printed at the end of build-install.sh
```

### What `./build-install.sh` does

- Compiles with `github.com/dlvhdr/gh-dash/v4/cmd.{Version,Commit,Date,BuiltBy}` ldflags.
- Verifies `search(type: ISSUE_ADVANCED` is present in the built binary (aborts if missing).
- Backs up the existing installed binary to `gh-dash.bak-<YYYYMMDD-HHMMSS>`.
- Atomically installs and ad-hoc signs (`codesign --sign - --force`) for macOS arm64 (unsigned locally-built Go binaries are killed with exit 137 / `SIGKILL`).
- Verifies the code signature, `ISSUE_ADVANCED` string, and `--version` output.
- Updates `~/.local/share/gh/extensions/gh-dash/manifest.yml` (`tag:`) to match the upstream base tag.
- Creates an annotated git tag `<upstream-tag>-local.<N>` when the working tree is clean (skipped with `--no-tag` or when uncommitted changes are present).

## Upgrade to a New Upstream Release (`<new-tag>`)

Add the `upstream` remote first if it is not already configured in this clone:

```sh
git remote add upstream https://github.com/dlvhdr/gh-dash.git
```

Rebase `robin-custom` onto the new upstream tag, rebuild, and push:

```sh
export https_proxy=http://127.0.0.1:8118 http_proxy=http://127.0.0.1:8118
git fetch upstream --tags
git checkout robin-custom
git rebase <new-tag>        # resolve any conflicts or drop patches merged upstream
./build-install.sh          # compiles, verifies ISSUE_ADVANCED, backs up, signs, installs, tags <new-tag>-local.1
git push --force-with-lease origin robin-custom
git push origin <new-tag>-local.1
```

## Rollback to a Previous Build

Backups created by `./build-install.sh` are already ad-hoc signed, so no re-signing is needed after restoring:

```sh
ls -lt ~/.local/share/gh/extensions/gh-dash/gh-dash.bak-*
cp -p ~/.local/share/gh/extensions/gh-dash/gh-dash.bak-<timestamp> ~/.local/share/gh/extensions/gh-dash/gh-dash
```

## Existing Patch Stack Overview (on top of `v4.27.0`)

- `c448d26` — `feat(keybindings): add optional prompt confirmation for custom PR keybindings`
- `b09ed0a` — `fix(search): use GraphQL ISSUE_ADVANCED type for OR/boolean filters`
- `18dc1e5` — `fix(config): skip merging global config when an explicit or repo config is used`
- `8c8a25b` — `feat(ui): hide Issues view and footer button when issuesSections is empty`
- `d0b87b7` — `fix(tui): disable mouse capture to restore native text selection`
- `b89ef0b` — `feat(prs): show stacked PR icon when base branch matches another open PR`
- `688556b` — `chore: add build-install.sh for compiling, backing up, signing, and tagging local builds`
- `baed8b7` — `fix(build): update gh extension manifest.yml tag on install`
- `82de7c5` — `feat(prs): add option+/ fuzzy search for current tab PRs`
- `055f59d` — `docs: add AGENTS.md with robin-custom patch, build, and rollback workflow`
- `bcb92d9` — `fix(tui): stop refetching/paging rows when terminal regains focus`
- `74f952c` — `chore(build): verify full patch stack in build-install.sh`
- (this change) — `docs(agents): require pull requests to be based on robin-custom`

### Patch registry (`patches.txt`)

- `patches.txt` lists the exact commit subjects that make up the patch stack. `./build-install.sh` aborts (tag builds) or warns (`--no-tag`) if HEAD is not `robin-custom`, a registered patch is missing from `<upstream-tag>..HEAD`, or a commit in that range is not registered.
- **When adding a new patch commit, append its exact subject to `patches.txt` in the same commit.** After a rebase, subjects stay the same, so the registry keeps working.
