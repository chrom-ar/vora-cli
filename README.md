# Vora CLI

Use [Vora](https://app.vora.chrom.ar) from the terminal: the scans of
your code, what they found, and following a scan live. One static
binary, for people, their coding agents and CI.

> Work in progress: nothing is released yet, and the commands come as
> Vora's API does.

```sh
vora login
vora scans start acme/api --ref feat/export
vora scans follow
vora findings list --severity high
vora findings show
```

## Exit codes

`0` done; `1` Vora refused or failed (not found, not allowed, validation,
network); `2` a usage mistake; `3` not signed in, a rejected or revoked
token, or a read-only token asked to change something.

## Development

```sh
make check          # gofmt, tidy, vet, staticcheck, golangci-lint, tests, govulncheck, cross-builds
make build          # bin/vora
make update         # latest dependencies and tools, then make check
make release        # tag the next patch version (BUMP=minor|major, or V=1.2.3); CI publishes
```
