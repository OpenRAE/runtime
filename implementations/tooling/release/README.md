# Runtime publication

[Issue 60](https://github.com/OpenRAE/runtime/issues/60) governs the first runtime release.
The SDL dependency is `v0.16.0`; the first runtime version is `0.1.0`.

The active workflows are in `.github/workflows/`.
They follow SDL: Release Please maintains the release PR and creates an untagged draft
when that PR merges. The workflow checks the exact release commit, builds and checks
six files, signs them and admits them. A separate authorization job permits publication.
The publisher uses retained bytes and creates the module tag only after its checks.
The workflow opens a back-merge PR only after publication succeeds.

Runtime uses its existing CI and release tools for these steps.
No SDL release workflow or credential is required.
The root `release-please-config.json` and `.release-please-manifest.json` are authoritative.
The earlier prepared configuration and manifest are retained only as extraction records.

Protect `implementations/go/v*` tags against update and deletion.
Publication uses the repository's GitHub token on protected `main`.
Do not copy credentials from SDL.
Keep admission, authorization and retained artifacts after a failure.
Retry with the exact admitted bytes and current draft state. Never move a published tag.

The publisher tools retain the origins recorded in
[the third-party notices](../../../THIRD_PARTY_NOTICES.md).
