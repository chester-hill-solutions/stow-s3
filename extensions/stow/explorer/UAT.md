# Stow Explorer acceptance profiles

Scope: `stow-s3 ui` in a local Chrome browser. Use the [Explorer guide](../README.md#stow-explorer) as the acceptance contract. The CLI sets up synthetic data; evaluate the browser as a read-only user. The MCP App host and the standalone S3 service have separate tests.

## Run

Build the current checkout with `make build` at the repository root. With the extension dependencies installed, run from `extensions/stow`:

```sh
bun run uat --list
bun run uat workspace history
bun run uat
```

- **Smoke:** `workspace history` for the working-to-saved journey, or `bucket` for the object store.
- **Focused:** select the rows affected by the change, including the relevant recovery or input method. For example, run `bun run uat workspace keyboard mobile` for file navigation. Include `first-run team reconnect` for launch changes. Default to all twelve for Explorer as a whole.
- **Release:** run all twelve and inspect the evidence for each. Check that any separate platform or human requirements in the release plan have their own evidence.
- **Named:** pass the exact IDs separated by spaces. An unknown ID fails before starting a server.

## Required outcomes

Every selected profile must complete without browser errors or a launch token remaining in the address bar. Each starts with a new browser context and temporary registry or object store. Desktop uses 1366 × 850. The mobile row uses Chrome touch emulation.

| Profile | User and starting condition | Acceptance criteria |
| --- | --- | --- |
| `limits` | Reviewer with a partial registry and a multipage folder | Check a second-page match, binary preview, incomplete history and byte-verified reconstruction of a 65,537-byte saved file. |
| `restore` | Reviewer with two checkpoints and later edits | Compare saved and working text. Resume the same workspace, restore the selected checkpoint separately and verify both copies. |
| `references` | Agent host with live and saved resource profiles | Copy both references through Chrome. Edit the working file, then read each with its matching native MCP scope. |
| `cleanup` | Registry owner with an unavailable directory | Inspect checkpoint consequences, move a synthetic root, then verify pruning removes the missing record and checkpoints while preserving the moved files. |
| `team` | Agent host with a Git project, custom team registry and unrelated workspace | Run the site setup with local Git, Bash and jq. Start in the nested working directory. Confirm the team ID and file across CLI, scoped MCP and Explorer while the base registry shows only the decoy. |
| `first-run` | New user, empty registry | Recognize the empty state and preparation command. Prepare a synthetic workspace externally, refresh and find the file with no checkpoints yet. |
| `workspace` | Returning reader, seeded working directory | Filter and clear, sort by size, open a nested file and return via Root. See working bytes, a size limit for 65,537 bytes, and HTML as text. Private `.env` stays out of the listing. |
| `history` | Reviewer with two checkpoints and later edits | Open the older README, compare “First version” to “Next version” in order, return to “Working version” and confirm the file on disk is unchanged. |
| `keyboard` | Reader using Tab, typing, Enter and Space | Filter and open README with visible focus, dismiss the preview, and return focus to its file. |
| `mobile` | Touch user, 375 × 812 | Tap to preview without horizontal document overflow, close, enter a folder and read its file. |
| `reconnect` | Reader returning after an external edit | Reload in the same tab with the launch fragment gone, reopen README and see the revised content. |
| `bucket` | Developer inspecting a single native bucket | Recover from a prefix with no matches, find `reports/daily.txt` and read “Daily report”. |

Set `EXPLORER_SHOTS` to a fresh private directory for profile-prefixed screenshots. Check the named subtests and record each outcome. `CHROME_BIN` selects a local Chrome executable; `STOW_BLOOD_APP` selects a built native binary. A missing browser blocks explicit UAT. The ordinary extension tests can skip browser checks on machines without Chrome.

Treat emulation, keyboard-only navigation and same-tab reload as exactly those observations. Physical devices, screen readers and server restart require separate evidence. No write, approval or upstream profile applies to this local viewer. Stop owned services and discard fixtures; keep only requested evidence.

For the separate account-based service, run `bun run test:host`. The
[hosted profiles](../../../docs/guides/self-hosted-explorer.md#implementation-and-acceptance)
require a fresh service and separate browser sessions. Never save an active
invitation URL in screenshots or test reports.
