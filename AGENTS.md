# AGENTS.md

An OpenTofu / Terraform provider for Discord guild infrastructure (`kirchdev/discord`), built on `terraform-plugin-framework`. The unit of work is a resource or data source in `internal/provider/`; the REST client is `internal/client/`.

## Commands

| Command                       | Note                                                                                                            |
| :---------------------------- | :-------------------------------------------------------------------------------------------------------------- |
| `pnpm check && go test ./...` | **The gate** — oxlint + oxfmt over JS/JSON/YAML/MD, then the Go unit tests. Run before every push.              |
| `make testacc`                | Mock acceptance tests against an in-memory Discord API — no token, but needs `tofu` or `terraform` on PATH.     |
| `make docs`                   | Regenerates `docs/` from the provider schema and `examples/` (tfplugindocs); needs `tofu`/`terraform` and `jq`. |
| `make vuln`                   | `govulncheck ./...` — reachable vulnerabilities, standard library included.                                     |

## Never

- **Never hand-edit `docs/`** — edit the schema descriptions in `internal/provider/` or the files in `examples/`, then run `make docs`. **Never hand-edit `CHANGELOG.md`** — bumpthis owns it.
- **Never use `terraform-plugin-sdk/v2`** — it is only an indirect dependency; resources use `terraform-plugin-framework`.
- **Never `--no-verify`** — commitlint (Conventional Commits) and lint-staged run on every commit.

## Traps

- **Snowflake IDs and permission bitfields are decimal strings** — preserve their full precision. Follow the resource schema for other IDs and numeric values. Role `colors` contains nested RGB integers. The scalar `color` is deprecated.
- **Resources never handle `429`** — `internal/client/client.go` retries rate limits for all methods. It retries transient `5xx` responses only for GET, PUT and DELETE.
- **Existing guild settings** — `discord_managed_server` and `discord_role_everyone` adopt via PATCH. The `@everyone` role ID equals the guild ID. Onboarding uses PUT. Destroy leaves all three in place. The welcome screen uses PATCH and destroy disables it.
- **Role position has its own endpoint** — a `[{id, position}]` PATCH on the guild role collection, not the role-modify body.
- **Channel overwrites have one owner** — a channel's `permissions` attribute conflicts with `discord_channel_permission` and with `sync_perms_with_category = true`.
- **Refresh follows the API contract** — read nested onboarding `prompts` and options back from Discord. Preserve the configured `discord_application_command.options_json` and original image upload bytes in state. Discord returns image hashes. Use `discord_local_image` for image data URIs.
- **Raise `toolchain` in `go.mod` when a Go patch fixes the standard library** — CI and the release build with that line; keep it at or above the version the local `golangci-lint` was built with and one the CI `golangci-lint` (the `_ci-go.yml` default in `kirchDev/workflows`) supports.
- **README and meta files keep the kirchDev house style** — centered hero block, the section emojis `README.md` already uses, GitHub callouts, the MIT license footer; lint-staged skips `README.md` so oxfmt does not reflow it.
- **Only `feat` and `fix` reach a release** — bumpthis on `main` cuts the version, CHANGELOG and tag; goreleaser appends the signed archives.

## Where it is decided

- Contributor workflow — [`CONTRIBUTING.md`](CONTRIBUTING.md)
- Exemplars for new entities — `internal/provider/role_resource.go` (CRUD), `text_channel_resource.go` with `channel_common.go` (channel kinds), `server_data_source.go` (API read), `color_data_source.go` (compute-only); permission keys in `permissions.go`
- Provider conventions shared across the kirchDev providers — the sibling `../terraform-provider-laravelforge`
