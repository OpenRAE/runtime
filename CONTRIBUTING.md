# Contribute

Target the protected `dev` branch.
Link the issue and the applicable canonical RAE requirements.
Use a Conventional Commit title.
Explain the change and its verification.
`@Brad-Edwards` owns repository and security decisions.

## Check a change

Install Go 1.27.5, Git, jq, Bash and Vale 3.15.2.
Run these commands from the repository root.

```sh
make tools
make fixtures
make test PACKAGE=./runtime/httpapi TEST='^TestSecurityCopiesAuthorityAndNeverFallsBackFromBadBearer$'
```

The first two commands obtain pinned tools and test data.
`make fixtures` refreshes the ignored test inputs under `.tools/fixtures`.
Use explicit test cases locally.
Use `make build`, `make lint`, `make architecture` and `make docs` for the relevant checks.
Run `make wiring` to see the dependency graph.
The command `make design-acceptance` accepts a JSON test selection on standard input.

CI checks compilation, dependencies, API declarations, licences, style and regression tests.
It runs race detection, PostgreSQL and Temporal integration tests, coverage and bounded fuzz tests.
Race detection runs in separate control-plane and other-package jobs.
Coverage runs in one job.
The statement coverage floor is 90%.
Title and body checks validate the pull request on both pull request and merge-group events.
Regression checks use the merge group's base revision when available.
SonarCloud analysis runs on protected-branch pushes after merge.
Pull request checks run without the SonarCloud token.
Store its Actions credential only in the `sonar` environment.
Allow only the `dev` and `main` branches to use that environment.
Do not expose that credential as a repository or organization secret to this repository.
On `dev`, GitHub requires a code-owner review and dismisses stale approvals.
The existing administrator bypass still applies.
Only administrators can update the bootstrap `main` branch.
Use the CI workflow input for mutation diagnostics.

## Preserve the split

Follow the [Go standards](docs/decisions/adrs/adr-121-go-engineering-standards.md) and [architecture rules](docs/decisions/adrs/adr-122-go-architecture-model.md).
Read the [extraction record](docs/extraction.md) before updating the RAE dependency.
Keep canonical fixtures and schemas in RAE.
Preserve the [dependency direction](docs/architecture.md).

Run `grndctl doctor` from this checkout.
The project uses its own Ground Control and SonarCloud identities.
Keep credentials outside the repository.
Build and test jobs have read access only.
Publication stays disabled until [the common launch](https://github.com/OpenRAE/rae/issues/1804).
