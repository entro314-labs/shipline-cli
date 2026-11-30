# Security

## Reporting a vulnerability

Please do not open a public issue for a security problem. Report it privately through
**Security → Report a vulnerability** on this repository, or write to the contact address on
[ship.entro314.com/legal/notice](https://ship.entro314.com/legal/notice).

Say what the problem is, what someone could do with it, how to reproduce it, and the version
(`shipline version`) and operating system you saw it on.

## What the CLI holds and sends

- The device token is kept in `~/.config/shipline/config.json` (mode 0600) and nowhere else.
  `shipline mcp-headers` hands it to Claude Code on request, so no agent configuration file
  holds it.
- What a sync sends is listed on the [privacy page](https://ship.entro314.com/privacy); the code
  is in `internal/scan`.
- `shipline extract` runs Claude Code or Codex shut in. Claude Code can read and search, run
  git's read-only commands and the two Shipline operations it needs, and nothing else: it cannot
  write a file and has no network tool. Codex runs in its read-only sandbox without the network,
  and the CLI sends its findings after it ends. The README says which model reads what.

## Verifying a release

Every release carries SHA-256 checksums, a Cosign signature for each file, and an SBOM (SPDX) for
each archive. The macOS binary is signed with a Developer ID and notarized by Apple.

```bash
# The archive is the one the release was built with
sha256sum -c checksums.txt --ignore-missing

# The checksums were signed by this repository's release workflow
cosign verify-blob \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github.com/entro314-labs/shipline-cli/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  checksums.txt
```

`install.sh` checks the checksum itself.
