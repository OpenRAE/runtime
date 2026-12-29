# Contribute

Target the protected `dev` branch.
The required maintainer check rejects feature pull requests to `main`, including those by the maintainer.
Only this repository's `dev` branch can pass that check for a promotion to `main`.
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
`make lint` includes `go mod tidy -diff` for both modules without changing their locks.
Run `make licenses` after [a change to a dependency](docs/explain/reference/consumer-licenses.md#change-a-dependency).
Run `make wiring` to see the dependency graph.
The command `make design-acceptance` accepts a JSON test selection on standard input.

CI checks compilation, dependencies, API declarations, licences, style and regression tests.
Feature pull requests to `dev` run the normal tests and coverage checks.
The model selects both the product and tooling modules for verification.
Each module has its own 90% statement coverage floor.
These checks retain the PostgreSQL and Temporal fixtures and the 90% statement coverage floor.
Only a pull request from this repository's `dev` branch to `main` adds race detection
and mutation tests.
Race detection runs in separate control-plane and other-package jobs.
Mutation coverage uses SDL's bounded baseline settings: serial Go packages, a 30-minute test deadline,
and its garbage collection and file-descriptor settings.
The mutation tool's explicit per-test deadlines still take precedence.
The mutation job has SDL's six-hour limit to complete both modules.
Protected-branch pushes and manual runs do not run those additional tests.
Bounded fuzz tests run in a separate job on every CI event.
Verification, release builds and admission require this job to succeed.
A failed, skipped, cancelled or missing fuzz result blocks these gates.
Separate title and body workflows validate pull requests to `dev` and `main`.
They also run for merge groups. A title or body edit restarts only these guards.
CI cancels earlier runs only for pull requests. Protected pushes retain their admission runs.
Regression checks compare the change with its base revision.
For the first promotion, `main` has no runtime code.
The approved comparison is the recorded runtime import at `1aee4a442f94bc8db707bec835aed1789d673452`.
Regression and mutation checks cover changes after that import.
This exception applies only to the initial `main` commit, `7510dac1c77e4e1ccbb7faec28ffe7954c3c4730`.
Later promotions use their normal merge base. Full tests and security checks cover all current code.
SonarCloud analysis runs on pushes to `dev` and `main` and on same-repository pull requests.
It does not run for fork or Dependabot pull requests, or manual runs.
The organization secret `SONAR_TOKEN` is shared with this repository, as with SDL.
Only `sonar-scan` reads it. This job has no environment restriction.
The required `sonar` check always runs and checks the scan result.
It requires success when analysis is required, and a skipped scan otherwise.
Verification, release builds and admission require a successful `sonar` check.
Sonar includes both Go modules and `tools`, with test files classified as tests.
The branch policies follow `OpenRAE/sdl`.
Both protected branches require current checks against the latest base.
The `dev` branch permits merge commits and squash merges.
The `main` branch permits merge commits and rebase merges.
There is no merge queue.
The maintainer check accepts `@Brad-Edwards` as the author without a review.
Other authors need the maintainer's approval of the current commit.
The administrator bypass follows SDL's policy.
CodeQL rejects high-severity security alerts and analysis errors.
The required checks also include dependency scanning and Python tooling compatibility.
Scorecard runs weekly, on branch protection changes and on pushes to `main`.
Dependabot checks Actions and both Go modules weekly and targets `dev`.
The split record and evidence govern the RAE pins. Dependabot cannot update them.
Published `v*` tags cannot be changed or deleted.
The `main` branch requires the race and mutation jobs as well as the normal checks.

## Preserve the split

Follow the [Go standards](docs/decisions/adrs/adr-121-go-engineering-standards.md) and [architecture rules](docs/decisions/adrs/adr-122-go-architecture-model.md).
Read the [extraction record](docs/extraction.md) before updating the RAE dependency.
Keep canonical fixtures and schemas in RAE.
Preserve the [dependency direction](docs/architecture.md).

Run `grndctl doctor` from this checkout.
The project uses its own Ground Control and SonarCloud identities.
Keep credentials outside the repository.
Build and test jobs have read access only.
Pull requests run unsigned release checks. Protected pushes can sign and admit the same six files.
See the [release reference](docs/explain/reference/go-release.md) for commands and evidence limits.
Publication stays disabled until [the runtime release](https://github.com/OpenRAE/runtime/issues/60).
