# Contributing to terraform-provider-discord

Thanks for taking the time to contribute! 🛠️ This document covers what you need to get a PR landed.

## Code of Conduct

This project follows the [Contributor Covenant Code of Conduct](CODE_OF_CONDUCT.md). By participating, you agree to uphold it.

## Reporting issues

- **Bugs**: open a [Bug report](https://github.com/kirchDev/terraform-provider-discord/issues/new?template=bug_report.yml) with a minimal reproduction if at all possible.
- **Feature requests**: open a [Feature request](https://github.com/kirchDev/terraform-provider-discord/issues/new?template=feature_request.yml).
- **Questions & ideas, or something that might be a bug**: start in the [Discord forum](https://discord.kirch.dev/) — that's where the low-friction, unconfirmed stuff lives.
- **Security vulnerabilities**: **do not** open a public issue. Follow [SECURITY.md](SECURITY.md).

## Development setup

Requirements:

- **Go 1.27+** (the provider; `go.mod` pins `toolchain go1.27.5`, which Go fetches on its own), `golangci-lint` and `govulncheck` (`go install golang.org/x/vuln/cmd/govulncheck@latest`)
- Node **24+** and **pnpm 12** (the meta layer: lint/format/hooks/release tooling)
- `git`; OpenTofu or Terraform to load the built binary
- A Discord bot token (`DISCORD_TOKEN`) if you want to run against the live API

Clone and install:

```bash
git clone https://github.com/kirchDev/terraform-provider-discord.git
cd terraform-provider-discord
pnpm install   # wires husky hooks
make build     # builds the provider binary
```

## Running the suite

| Command                       | What it does                              |
| :---------------------------- | :---------------------------------------- |
| `pnpm check && go test ./...` | **The gate** — run it before every push.  |
| `make build`                  | Build the provider binary.                |
| `make vet`                    | `go vet ./...`.                           |
| `make test`                   | Go unit tests.                            |
| `make testacc`                | Mock acceptance tests (no token needed).  |
| `pnpm lint`                   | oxlint across the repo.                   |
| `pnpm format`                 | oxfmt check across JS / JSON / YAML / MD. |
| `pnpm check`                  | Runs `lint` and `format`.                 |
| `pnpm check:fix`              | Auto-fix lint + format issues.            |

The Go unit tests run without a Terraform CLI. For `make testacc`, the mock harness looks for `tofu` and then `terraform` on `PATH`. Set `TF_ACC_TERRAFORM_PATH` to select a specific binary. The tests use local HTTP servers and synthetic credentials.

After editing a schema description or example, run `make docs` with `jq` and either CLI installed. The generator builds the local provider. Set `TFPLUGINDOCS_VERSION` to reproduce a particular version of the documentation tool.

## Branching & PRs

1. **Don't push directly to `main`.** Branch off `dev` for every change.
2. **Conventional Commits required.** Commitlint enforces this on every commit. Examples:
   - `feat(role): add discord_role resource`
   - `fix(client): honour 429 retry_after`
   - `docs(readme): document the provider config block`
   - `chore(deps): bump terraform-plugin-framework`
   - Breaking changes: `feat!: ...` or include `BREAKING CHANGE:` in the body.
3. **Signed commits required.** `dev` and `main` only accept commits with a verified signature (GPG or SSH) — see GitHub's guide to [signing commits](https://docs.github.com/en/authentication/managing-commit-signature-verification/signing-commits). To sign commits you already made, run `git rebase --exec 'git commit --amend --no-edit -S' <base>` and force-push.
4. **One concern per PR.** Smaller PRs land faster.
5. **Update relevant docs.** README, CONTRIBUTING, or resource docs if you change behaviour.

## Style & quality gates

Husky runs the following on `git commit`:

- **JS** → `oxlint --fix` + `oxfmt`
- **JSON / YAML / MD** → `oxfmt` (`README.md`, `docs/` and `CHANGELOG.md` are skipped)
- **Commit message** → commitlint

For Go, run `make fmt && make vet` before pushing — CI gofmt-checks, vets, builds and tests. If a hook fails, fix the issue and commit again. **Don't `--no-verify`** unless I explicitly ask.

> [!TIP]
> Run `pnpm check:fix` and `make fmt` before opening a PR — saves a CI cycle.

## Releases

bumpthis cuts versions, the changelog and tags on `main`; a push to `dev` opens the promotion PR into `main`. Only `feat` and `fix` commits produce a release.

## License

By contributing, you agree that your contributions will be licensed under the [MIT License](LICENSE).
