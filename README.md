# Vora CLI

Use [Vora](https://app.vora.chrom.ar) from the terminal: the scans of
your code and what they found. One static binary, for people, their
coding agents and CI.

```sh
vora login
vora use acme/api
vora scans start acme/api --ref main
vora findings list --severity high
vora findings show 3f1c9a52-6b7e-4d21-9c0a-52e4b6a8d0f1
```

## Install

```sh
curl -fsSL https://packages.chrom.ar/vora/install.sh | sh       # macOS and Linux
brew install chrom-ar/tap/vora                              # or Homebrew
go install github.com/chrom-ar/vora-cli/cmd/vora@latest
```

The installer checks the download against the release's checksums and
puts `vora` in `/usr/local/bin` when it can, else `~/.local/bin`
(`VORA_INSTALL_DIR` picks another). At a terminal, `vora` says when a
new version is out, at most once a day (`VORA_NO_UPDATE_NOTIFIER=1`
turns it off). `vora version` checks now, anywhere (`--json` for
scripts and agents), and says how to upgrade.

On Debian and Ubuntu (after adding Chroma's apt repository once, as in
[chrom-ar/packages](https://github.com/chrom-ar/packages)):
`sudo apt install vora`; on Fedora and RHEL: `sudo dnf install vora`.
Every release also has archives and `.deb`, `.rpm` and `.apk` packages
for macOS, Linux and Windows on amd64 and arm64:
[releases](https://github.com/chrom-ar/vora-cli/releases).

## Signing in

```sh
vora login            # approve the code in the browser
vora whoami
vora logout           # revokes this machine's token and forgets it
```

You approve the code on Vora's page, where you name the token and choose
whether it may change anything or only read, and whether it is for an
agent; `vora login --agent` starts with that last toggle on. The token
is kept in the system keychain, or in a file only you can read. For a
local Vora, `--url http://localhost:4000`.

A token from `vora login` lasts 90 days: `vora whoami` says when it
ends, every command warns in its last week, and once it has expired vora
says so (exit 3). Run `vora login` again for a new one.

In CI and for agents, set `VORA_TOKEN` (make one in Vora's settings,
under Personal tokens), and `VORA_URL` for a Vora other than
app.vora.chrom.ar. A token made for an agent can't dismiss or accept a
finding that tries to steer an agent: only a person's token can.

## Organizations and workspaces

```sh
vora orgs list
vora orgs domains                          # email domains that use your single sign-on
vora orgs domains add example.com          # prints the TXT record to publish
vora orgs domains check example.com        # verify it; remove takes one off
vora workspaces list --org acme
vora use acme/produccion   # the default for commands on this Vora
vora use                  # show it; vora use --clear forgets it
```

Every command takes its organization and workspace from `--org` and
`--workspace` (or `VORA_ORG` and `VORA_WORKSPACE`), else from the
default `vora use` set, else from the only one there is. When several
are possible, the command says which and exits 2.

## Scans

```sh
vora repos list                                   # what a scan needs
vora scans start acme/api --ref main              # a branch's head
vora scans start acme/api --ref main --follow     # then follow it live
vora scans start acme/api --pr 166                # a merge request
vora scans start acme/api --sha 30d3c294…         # a commit
vora scans list                                   # newest first
vora scans list --status failed acme/web
vora scans show 71992ec0-b1e4-4569-b4c9-b2946c3b31b1
vora scans follow 71992ec0-b1e4-4569-b4c9-b2946c3b31b1   # live, until it ends
vora scans estimate acme/api                      # what a full scan would take
vora scans list --needs-approval                  # outsiders' pull requests that wait
vora scans approve 4b7d2e90                       # scan one, and its later pushes; asks first
```

`vora scans follow` prints the scan's findings as they are recorded or
change, then how it ended; `--json` prints one event per line. In CI,
`vora scans start acme/api --ref main --follow --fail-on high` exits 4
when the scan failed, or once it ends:

- findings that severe still need action: open, acknowledged or to verify
  and, for a pull request, whichever of its scans found them;
- a pull request breaks the condition a risk was accepted on, or leaves
  it unconfirmed (`broken_conditions`);
- something wasn't reviewed: some files, or all of them when the scan was
  skipped (`not_reviewed`); or
- the scan waits for approval (`needs_approval`).

Without `--fail-on` those are only said. Ctrl-C stops following, not the
scan.

A scan of the default branch, or of its head commit, is a full one: it
reviews every file, in batches. `scans estimate` says about what one costs
and takes; `scans start` doesn't ask. `scans show` says how many files a
scan reviewed and which it didn't, where no findings doesn't mean clean.

A scan of a branch other than the default one, or of a commit other
than its head, keeps its findings apart from the repository's: vora
says so when it starts, and `--scope branch:<name>` (or
`commit:<sha>`) lists them, on `scans list` and `findings list`.

A repository is named by its full name or its id. A scan or a finding
by its id, its first eight or more characters, or its web address.
Tables show the first eight characters of an id. When those start more
than one, vora lists the matches and exits 2: give more of it.

## Findings

```sh
vora findings list                                # the open ones
vora findings list --severity high                # high only
vora findings list --severity medium              # medium and high
vora findings list --status all --repo acme/api --q "shell"
vora findings show 3f1c9a52                        # where, why, how to fix
vora findings dismiss 3f1c9a52 --reason 'Sanitized first' --reason-code not_exploitable
vora findings accept 3f1c9a52 --reason 'Known and scheduled'
vora findings reopen 3f1c9a52
vora findings resolve 3f1c9a52 --reason 'Patched in !42'  # confirm it fixed
vora findings dismiss 3f1c9a52 --reason 'Test fixture' --reason-code false_positive --rule
```

`--rule` also writes the rule that keeps that finding dismissed in later
scans (it needs leave to write rules).

Accept a risk only while a condition holds: Vora checks it on every scan
of the default branch, and of the `--repo` repositories, and moves the
finding to `needs_verification` when it breaks.

```sh
vora findings accept 3f1c9a52 --reason 'Reviewed with the platform team' \
  --condition 'Only while the worker image is built without fixtures/' --repo acme/infra
vora findings list --status needs_verification
```

Say when an accepted risk is decided again, and who answers for it.
Accepting again sets both anew, so repeat them.

```sh
vora findings accept 3f1c9a52 --reason 'Until the migration' --review-at 2027-03-01 --owner ana@acme.example
vora findings list --review due        # a date within a week, or past
```

For a leaked secret, say what happened to it:

```sh
vora findings resolve 3f1c9a52 --rotated       # or --removed-only: still valid
vora findings list --rotation pending          # fixed, but not rotated
```

When someone replies in the thread Vora opened on a merge request, Vora
reads the reply as a decision and waits for you: `findings show` prints
it, and `findings list` marks the finding with `*`.

```sh
vora findings replies 3f1c9a52    # the thread's replies, and what Vora read
vora findings apply 3f1c9a52      # make the change, as you
vora findings ignore 3f1c9a52     # leave it
```

An agent can ask a person to decide instead of deciding. The proposal
waits like a reply's does; nothing changes until someone applies it.

```sh
vora findings propose 3f1c9a52 dismiss --reason-code false_positive \
  --reason 'The value is a bound parameter' --evidence-file evidence.txt
```

Take them out as a file, with the same filters as `list`, up to 10,000:

```sh
vora findings export -o findings.csv
vora findings export --status all --repo acme/api --format json -o api.json
```

To keep a copy in step, list what changed since your last run, in any
status, oldest change first:

```sh
vora findings list --updated-since 2026-12-01T09:00:00Z --all --json
vora findings list --since 7d --until 1d          # found in that window
vora findings list --repo acme/api --pull-request 42
vora findings list --fingerprint <fp>             # the same problem on every branch
```

Keep the largest `updated_at` you processed and ask next time from five
minutes before it: a scan's changes can land just behind a mark you
already passed. Skip the rows you've already seen.

`--updated-since`, `--since` and `--until` take a date, an RFC 3339 time
or a duration back from now (`24h`, `7d`).

The reason codes are `false_positive`, `not_exploitable`,
`accepted_risk`, `fixed_elsewhere`, `duplicate` and `rule`. Where your
organization signs a change, vora says so and gives the page to sign on.

Every list takes `--limit` (1 to 100), `--cursor` (from the `More:` line
on stderr) and `--all` (every page).

## Groups

A group gathers findings that share one cause, to decide them together.
Each keeps its own status and history.

```sh
vora groups suggestions                        # open findings that look alike
vora groups create 'AWS keys' --suggestion c0ffeec0
vora groups create 'Role checks' 3f1c9a52 c238366c --note 'One middleware is missing'
vora groups add 'Role checks' 71992ec0         # remove takes it out
vora groups show 'Role checks'
vora findings list --group 'Role checks'       # in every status
vora groups delete 'Role checks'               # its findings stay; asks first
```

## Rules

A rule tells Vora something in your code is on purpose, so the findings
it covers are resolved, now and in later scans. Rules are the
workspace's, unless `--repo` makes them one repository's.

```sh
vora rules create prose 'Image tags are immutable in our ECR'
vora rules create prose 'Test keys only' --category credentials --file-glob 'test/**'
vora rules create file-glob 'infra/nonprod/**' --reason 'WAF logs are off in nonprod on purpose'
vora rules create anchor src/app.ts:12-14 --category injection --repo acme/api
vora rules list                        # active ones; --status proposed, retired
vora rules list --for acme/api         # every rule that applies there
vora rules show 5e1a2b3c
vora rules edit 5e1a2b3c --category '' # an empty value clears it
vora rules activate 5e1a2b3c           # one Vora proposed
vora rules exclude 5e1a2b3c --repo acme/api --reason 'Mutable tags here'
vora rules include 5e1a2b3c --repo acme/api
vora rules retire 5e1a2b3c --reason 'Tags are mutable now'
```

Rewording a rule that has already resolved findings makes a new one:
vora names it. Retiring a rule reopens what it resolved.

Try a rule before it resolves anything: `--preview` proposes it and
judges it on the open findings; `--wait` follows that live.

```sh
vora rules create prose 'Scripts under lib/app/shell.ex only run in the build image' --preview --wait
vora rules preview 5e1a2b3c --findings resolves   # or near-misses
vora rules activate 5e1a2b3c
```

## Profiles

A profile is a team's part of the workspace: the repositories and paths
it owns, its people, its merge gate. Its people decide the findings
there; its leads run its rules.

```sh
vora profiles list
vora profiles create DevOps --scope 'acme/infra-*' --scope 'acme/api:deploy/**,terraform/**' --gate high
vora profiles show DevOps
vora profiles members DevOps --lead ana@acme.example --add luis@acme.example
vora profiles members DevOps --remove luis@acme.example
vora profiles edit DevOps --context 'Terraform state lives in a private bucket.'
vora profiles severity DevOps --add 'credentials:nonprod/**=low'   # --remove, --clear
vora profiles mode any        # strict (the default) or any
vora profiles delete DevOps   # its rules retire; asks first
vora findings list --profile DevOps
vora rules create prose 'Plan files are reviewed by hand' --profile DevOps
```

## Context

What the reviewers are told before they read the code, so a finding the
context explains is dismissed instead of reported.

```sh
vora context show
vora context edit --file .vora/context.md          # - reads stdin; --clear removes it
vora context edit --paths .vora/context.md,docs/security.md
vora context show --repo acme/api                  # its own, and what its last scan used
vora context edit --repo acme/api --text 'The /internal routes are private' --no-inherit
```

## Settings

```sh
vora settings                                      # max acceptance, weekly sweep, replies, outsiders
vora settings edit --max-acceptance 90 --sweep on  # none for no limit
vora settings edit --trust-replies on              # replies change findings by themselves; asks first
vora settings edit --ignore-author atlantis-bot
vora settings edit --ask-outsiders on              # their pull requests wait for approval; off asks first
vora settings edit --repo acme/api --trust-replies inherit
vora repos links acme/api --add acme/infra         # also checked for accepted conditions
```

## Leaked credentials

Vora can ask a service whether a leaked credential still works. The
answer is on the Credential line of `vora findings show`.

```sh
vora credentials                                   # addresses, branches, proposals waiting
vora credentials add https://gitlab.example.com    # your own GitLab; edit and remove too
vora credentials branches --add 'release/*'        # besides the default branch
vora credentials propose 3f1c9a52 --name Ledgerly --address https://api.ledgerly.example/v1/me \
  --header x-api-key --at lib/ledger/client.ex:14  # never the credential itself
vora credentials proposals
vora credentials accept 2e3f4a5b --domain api.ledgerly.example
```

`accept` makes Vora send the leaked credentials to that address: it asks
first, or takes `--yes`.

## Webhooks

Vora POSTs a workspace's events to your receiver: a scan finished, failed
or was skipped; the prover proved, refuted or couldn't tell. Each POST is
signed: `X-Vora-Signature: sha256=<hex>`, the HMAC-SHA256 of the body
with the webhook's secret.

```sh
vora webhooks events                   # what you can subscribe to
vora webhooks create 'Triage agent' https://agent.example.com/vora --events scan.finished,scan.failed
vora webhooks list
vora webhooks test 7f0b1c2d            # 0 when the receiver answered 2xx
vora webhooks deliveries 7f0b1c2d      # newest first
vora webhooks redeliver 7f0b1c2d 9a8b7c6d
vora webhooks edit 7f0b1c2d --events scan.finished,scan.failed,scan.skipped
vora webhooks rotate 7f0b1c2d          # a new secret; the old one stops at once
vora webhooks delete 7f0b1c2d          # asks first; --yes when it can't
```

`create` and `rotate` print the secret once: keep it then, Vora won't
show it again.

## The fix loop

For a coding agent, or CI, closing the loop on a finding:

```sh
git push origin fix/shell
vora scans start acme/api --ref fix/shell            # or let your CI scan it
vora findings fixed 3f1c9a52 --ref fix/shell --wait  # 0 fixed, 4 still there
vora scans compare <scan>                            # what it fixed, left, brought and didn't review
```

`findings fixed` reads the branch's (`--ref`) or the commit's (`--sha`)
latest scan: exit `0` when the finding is gone, `4` when it's still
there, `1` when it hasn't been scanned, is being scanned, its scan
failed, or it didn't review the finding's file (`not_reviewed`): a
branch's scan reviews only the files that branch changes. `--wait`
follows a running scan live and asks again until `--timeout` (30m). With
`--ref`, the scan may be of an older commit than yours: vora prints the
commit it read; `--sha` asks about one exactly.

Vora's prover tries to prove a finding by exploiting it in a sandbox:

```sh
vora findings prove 3f1c9a52 --wait   # start an attempt and wait for it
vora findings proof 3f1c9a52          # the latest attempt
vora prover runs list                 # and runs show, attempts show
```

`proof` exits `0` once the attempt has a conclusion (proved, refuted,
inconclusive or needs review), and `1` while it runs, when it ended
without one, or when there is none.

## Global flags and environment

| Flag | Environment | |
|---|---|---|
| `--url` | `VORA_URL` | Which Vora. Default: the one last signed in to, else app.vora.chrom.ar |
| `--org` | `VORA_ORG` | Which organization |
| `--workspace` | `VORA_WORKSPACE` | Which workspace |
| | `VORA_TOKEN` | A personal token; always wins over the stored one |
| `--json` | | Vora's JSON as is |
| `--lang en\|es` | `VORA_LANG` | Language of Vora's messages |
| `-q`, `--quiet` | | Only errors and the essential result |
| `-v`, `--verbose` | `VORA_DEBUG=1` | Requests and timings on stderr; never tokens |
| `--no-color` | `NO_COLOR` | |

`--yes` answers yes to the commands that ask first. Without a terminal
they need it.

`vora completion bash|zsh|fish|powershell` prints shell completions.

## Exit codes

`0` done; `1` Vora refused or failed (not found, not allowed, validation,
network), or there is no organization or workspace; `2` a usage mistake,
an invalid parameter, or several organizations or workspaces to choose
from; `3` not signed in, a rejected or revoked token, a read-only token
asked to change something, or a sign-in denied or expired; `4` the scan
`scans follow` followed failed, `--fail-on` couldn't pass, or `findings fixed`
found the finding still there.

## Development

```sh
make check          # gofmt, tidy, vet, staticcheck, golangci-lint, tests, govulncheck, cross-builds
make build          # bin/vora
make update         # latest dependencies and tools, then make check
make release        # tag the next patch version (BUMP=minor|major, or V=1.2.3); CI publishes
make fixtures-sync  # Vora's API fixtures, rendered from its real controllers (../vora)
make fixtures-check # they match Vora's
```

The tests run against a fake Vora. Most of its answers are Vora's own
fixtures, rendered from its real controllers; the rest, in the same
format, are vora's cases, under
`internal/api/apitest/testdata/fixtures`.
