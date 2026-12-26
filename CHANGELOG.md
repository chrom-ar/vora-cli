# Changelog

What changed in each release of `vora`, for the people who use it.

## Unreleased

- **`--fail-on` is stricter**, so CI that passed may now exit 4. It counts
  what Vora's merge gate counts: acknowledged findings and those to verify
  too, not only open ones, and every finding of a pull request, whichever of
  its scans found it, and the accepted risks whose condition a pull request
  breaks or leaves unconfirmed (`broken_conditions`). It also exits 4 when
  files weren't reviewed or the scan was skipped (`not_reviewed`), and when
  it waits for approval (`needs_approval`).
- `scans show` and `follow` list those broken conditions.
- `scans show`, `list` and `follow` say what a scan didn't review, how far a
  full scan's batches got, and when there was nothing to review. What was
  found and what is left to decide are said apart.
- `findings fixed` exits 1 with `not_reviewed`, and `scans compare` lists
  them, when a scan doesn't report a finding but didn't review its file.
  That used to count as fixed.
- `vora scans estimate`: files, batches, cost and time of a full scan, which
  is what scanning the default branch now is. `scans start` says so.
- `vora scans approve` scans an outsider's pull request that waits, and asks
  first; `scans list --needs-approval` lists them. `vora settings` shows and
  `settings edit --ask-outsiders` changes whether they wait.
- `settings --repo --json`, and `settings edit --repo --json`, now answer
  `{"reply_trust": …, "outsiders": …}`, as `settings --json` does.
- `vora orgs domains`: the email domains that sign in through your identity
  provider; `add`, `check` and `remove`.
- `findings show` names an earlier, already decided finding in the same
  place, whose decision doesn't cover this one.

## 0.7.0

- `findings show` says whether a leaked credential still works, once Vora
  has asked the service.
- `vora credentials`: the addresses Vora may ask and the branches it
  checks; `add`, `edit` and `remove` a self-managed GitLab, and
  `branches`.
- `vora credentials propose`: say how to check a credential of a service
  Vora doesn't know. A person decides with `proposals`, `accept`,
  `dismiss` and `restore`. `accept` asks first, since Vora then sends
  leaked credentials to that address.
- Invisible characters and the ones that reorder text are shown as � in
  what Vora sends, so they can't disguise an address.

## 0.6.0

- A token that expires during `scans follow`, `findings fixed --wait` or
  `rules preview --wait` exits 3 with `token_expired` on the newer Vora
  too.
- `vora findings export`: every finding the filters match, as CSV or
  JSON, to stdout or a file (`-o`).
- `findings accept`, and `dismiss` with `accepted_risk`, take
  `--review-at` and `--owner`, and say which date and owner Vora kept.
  `findings list --review due` lists the ones to decide again.
- `findings resolve --rotated` and `--removed-only` say what happened to
  a leaked secret; `findings list --rotation pending|done` lists them.
- `vora findings propose`: ask a person to decide a finding, with the
  evidence. Made for agents.
- `vora groups`: list, suggestions, show, create, edit, delete, add and
  remove; `findings list --group`.
- `vora settings` shows and edits the longest acceptance, the weekly
  sweep, and whether merge request replies are trusted.
- `vora profiles severity` sets the severity of a profile's findings, and
  `vora repos links` the repositories conditions are also checked on.
- `findings show` prints the group, owner, review date, new path,
  severity rule, the context the scan was told, and the service token
  behind a change.
- `findings show`, `apply` and `ignore` say "proposal", not "reply", as
  agents file them too.
- `profiles create` and `edit --gate none` and `--gate medium` work: they
  sent values Vora doesn't take.
- An empty `--repo ''` (an unset variable) is a usage error where it made
  the change the whole workspace's: `context edit` and `rules create`.

## 0.5.0

- Tokens from `vora login` now last 90 days. `vora login` and
  `vora whoami` say when the token expires (or that it never does),
  every command warns in its last week, and an expired token says it
  expired (exit 3, code `token_expired`), also when it ends during
  `scans follow`.
- `vora profiles`: list, show, create, edit, delete, members (add,
  remove or set people by email) and mode. `findings list --profile`,
  `rules list --profile` and `rules create --profile`; `findings show`
  names a finding's profiles.
- Rule previews: `rules create … --preview` and `rules preview`, with
  `--wait` to follow it live and `--findings resolves|near-misses`.
- Replies in merge request threads: `findings show` prints the decision
  waiting for you, `findings list` marks it, and `findings replies`,
  `findings apply` and `findings ignore` act on it.
- `vora context show` and `edit`, for the workspace or one repository.
- `findings accept --condition` (and `--repo`): accept a risk only while
  a condition holds; `findings show` prints Vora's last check of it.
  `findings list --status` takes `conditional`, `needs_verification` and
  `unresolved`.

## 0.4.0

- `vora webhooks`: list, events, show, create, edit, rotate, test,
  delete, deliveries and redeliver. `create` and `rotate` print the
  signing secret once; `delete` asks first (`--yes` skips, and is needed
  when it can't ask); `test` exits 0 only when the receiver answered 2xx.

## 0.3.1

- `vora rules edit` no longer takes `--anchor`: an anchor rule's place
  can't change (Vora never changed it). Retire the rule and create a new
  one.

## 0.3.0

- `vora rules`: list, show, create, edit, retire, activate, and exclude
  or include a workspace rule in one repository. `rules create` takes the
  kind first: `prose '<statement>'`, `file-glob '<glob>' --reason …` or
  `anchor <path>:<lines>`.
- `vora findings resolve <id>`: confirm a finding fixed.
- `vora findings dismiss … --rule` also writes the rule that keeps it so.
- `vora findings list --updated-since` (every status, oldest change
  first, for keeping a copy in step), `--since`, `--until`,
  `--pull-request` (with `--repo`) and `--fingerprint`.
- `vora findings show` says who changed the status last, the pull
  request, the fingerprint and when the finding last changed.

## 0.2.0

- `vora findings fixed <id> --ref <branch>` (or `--sha <commit>`): did
  that branch's or commit's latest scan fix the finding? Exit 0 fixed, 4
  still there, 1 not scanned yet, being scanned or failed. `--wait`
  waits for the scan, until `--timeout`.
- `vora scans compare <scan>`: what a branch's or a commit's scan fixed,
  left and brought, against the repository's findings.
- `vora findings prove` asks Vora's prover to prove a finding, and `vora
  findings proof` shows the latest attempt (`--wait` on both). `vora
  prover runs list|show` and `vora prover attempts show`.

## 0.1.0

- `vora --help`, `vora --version` and `vora version`, which says whether
  a newer release is out and how to upgrade. At a terminal, `vora` says
  so once a day. The other commands come as Vora's API does.
- `vora login` signs in by approving a code in the browser; the token is
  kept in the system keychain, or in a file only you can read. `vora
  logout` revokes it and forgets it; `vora whoami` shows who it is and
  what it may do. `VORA_TOKEN` works in CI and for agents.
- `vora login --agent` asks for a token marked as an agent's.
- `vora orgs list` and `vora workspaces list`.
- `vora use <org>[/<workspace>]` sets the default organization and
  workspace for commands on a Vora. `--org`, `--workspace`, `VORA_ORG`
  and `VORA_WORKSPACE` win over it, and when there is only one it is
  implied; with several, the command lists them and exits 2.
- `-v`, `--verbose` (or `VORA_DEBUG=1`) shows requests and timings on
  stderr, never a token.
- `vora repos list`: the repositories a scan needs, by full name.
- `vora scans start <repository>` starts a scan of a branch (`--ref`), a
  commit (`--sha`) or a merge request (`--pr`), without asking. A commit
  already queued or running is refused, and vora says which scan.
- `vora scans list` and `vora scans show`: what was scanned, how it is
  going or ended, its findings by severity and, when it failed, why. A
  scan is its id or its web address.
- `vora findings list` and `vora findings show`: the open ones by
  default. `--severity medium` means medium and high; `--status all`
  every status; `--repo`, `--scan`, `--category` and `--q` narrow the
  list. `show` gives the explanation, the suggestion, the evidence, the
  regression tests and the preventive controls.
- `vora findings dismiss`, `accept` and `reopen` change a finding's
  status; a dismissal names one of six reason codes. Where your
  organization signs the change, vora gives the page to sign on.
- `vora scans follow` follows a scan live until it ends: its findings as
  they are recorded or change, then how it ended. `vora scans start
  --follow` does it after starting one. `--fail-on high` (or another
  level) exits 4 when open findings that severe are left, and a failed
  scan exits 4, for CI. `--json` prints one event per line.
- A scan of another branch or commit keeps its findings apart from the
  repository's; `vora scans start` and `scans show` say so, and
  `--scope branch:<name>` (or `commit:<sha>`) on `scans list` and
  `findings list` shows them.
- A scan or a finding can be named by its id's first eight or more
  characters, as tables show them. When they start more than one, vora
  lists the matches and exits 2.
