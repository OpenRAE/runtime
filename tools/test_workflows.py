"""Focused regression tests for the repository workflow security controls."""

import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import textwrap
import unittest

ROOT = Path(__file__).resolve().parents[1]
HEAD = "a" * 40


def review(state="APPROVED", commit=HEAD, user="Brad-Edwards"):
    return {"user": {"login": user}, "state": state, "commit_id": commit}


class WorkflowSecurityTests(unittest.TestCase):
    def test_comparison_base_limits_the_first_promotion_exception(self):
        script = (ROOT / "tools/resolve-comparison-base.sh").read_text()
        with tempfile.TemporaryDirectory() as directory:
            repo = Path(directory)
            env = {**os.environ, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull}
            def git(*args):
                return subprocess.run(["git", *args], cwd=repo, env=env, check=True,
                                      capture_output=True, text=True).stdout.strip()
            def commit(message):
                git("add", ".")
                git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                    "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", message)
                return git("rev-parse", "HEAD")
            git("init", "--quiet")
            (repo / "README").write_text("initial\n")
            initial = commit("initial")
            module = repo / "implementations/go"
            module.mkdir(parents=True)
            (module / "go.mod").write_text("module example.org/runtime\n")
            imported = commit("import")
            (repo / "README").write_text("normal base\n")
            normal = commit("normal base")
            (repo / "README").write_text("head\n")
            commit("head")
            # Fixture commit IDs stand in for the two pinned production commits.
            script = script.replace("7510dac1c77e4e1ccbb7faec28ffe7954c3c4730", initial)
            script = script.replace("1aee4a442f94bc8db707bec835aed1789d673452", imported)
            for base, expected in [(initial, imported), (normal, normal),
                                   ("", normal), ("missing", normal), ("--help", normal)]:
                with self.subTest(base=base):
                    result = subprocess.run(["bash", "-c", script, "--", base], cwd=repo,
                                            env=env, capture_output=True, text=True, check=True)
                    self.assertEqual(result.stdout.strip(), expected)
            git("checkout", "--quiet", "--detach", initial)
            refused = subprocess.run(["bash", "-c", script, "--", initial], cwd=repo,
                                     env=env, capture_output=True, text=True, check=False)
            self.assertNotEqual(refused.returncode, 0)
            self.assertEqual(refused.stdout, "")

    def test_mutation_diff_is_relative_to_each_module(self):
        make = (ROOT / "Makefile").read_text()
        mutation = make.split("\nmutation:", 1)[1].split("\n\n", 1)[0]
        config = dict(re.findall(r"(GIT_CONFIG_[A-Z_0-9]+)=([^ ]+)", mutation))
        with tempfile.TemporaryDirectory() as directory:
            repo = Path(directory)
            env = {**os.environ, **config, "GIT_CONFIG_NOSYSTEM": "1",
                   "GIT_CONFIG_GLOBAL": os.devnull}
            def git(*args, cwd=repo):
                return subprocess.run(["git", *args], cwd=cwd, env=env, check=True,
                                      capture_output=True, text=True).stdout.strip()
            git("init", "--quiet")
            for name in ["product", "tooling"]:
                module = repo / "implementations" / name
                module.mkdir(parents=True)
                (module / "sample.txt").write_text("original\n")
            git("add", ".")
            git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "fixture")
            for name in ["product", "tooling"]:
                (repo / "implementations" / name / "sample.txt").write_text("changed\n")
            for name in ["product", "tooling"]:
                with self.subTest(module=name):
                    self.assertEqual(git("diff", "--merge-base", "HEAD", "--name-only",
                                         cwd=repo / "implementations" / name), "sample.txt")

    def test_mutation_workers_receive_the_original_fixture_root(self):
        make = (ROOT / "Makefile").read_text()
        recipe = make.split("\nmutation:", 1)[1].split("\n\n", 1)[0]
        declaration = next((line.strip().removesuffix("\\").strip()
                            for line in recipe.splitlines()
                            if line.strip().startswith("RAES_RELEASE_TEST_REPO_ROOT=")), None)
        self.assertIsNotNone(declaration, "copied workers need the original repository fixtures")
        script = declaration.replace("$(CURDIR)", "${CHECKOUT_ROOT}")
        script += " bash -c 'printf %s \"$RAES_RELEASE_TEST_REPO_ROOT\"'"
        with tempfile.TemporaryDirectory() as copied_module:
            result = subprocess.run(["bash", "-c", script], cwd=copied_module,
                                    env={"PATH": os.defpath, "CHECKOUT_ROOT": str(ROOT)},
                                    capture_output=True, text=True, check=True)
        self.assertEqual(result.stdout, str(ROOT))

    def test_tooling_mutation_tests_the_module_with_command_packages(self):
        make = (ROOT / "Makefile").read_text()
        recipe = make.split("\nmutation:", 1)[1].split("\n\n", 1)[0]
        selection = next(line.strip().removesuffix("\\").strip()
                         for line in recipe.splitlines()
                         if line.strip().startswith("mutation_args="))
        invocation = next(line.strip().removesuffix("\\").strip().removesuffix(")")
                          for line in recipe.splitlines() if '"$(TOOLS_BIN)/gremlins" unleash' in line)
        invocation = invocation.replace('"$(TOOLS_BIN)/gremlins"', "printf '%s\\n'")
        script = (selection + "\n" + invocation).replace("$$", "$")
        script = script.replace("$(CURDIR)", "${CHECKOUT_ROOT}").replace("$(BASE)", "${COMPARISON_BASE}")
        for module, whole_module in [("implementations/go", False), ("implementations/tooling/go", True)]:
            with self.subTest(module=module):
                result = subprocess.run(["bash", "-c", script],
                                        env={"PATH": os.defpath, "module": module,
                                             "CHECKOUT_ROOT": str(ROOT), "COMPARISON_BASE": HEAD},
                                        capture_output=True, text=True, check=True)
                args = result.stdout.splitlines()
                self.assertEqual(args[0], "unleash")
                self.assertEqual("--integration" in args, whole_module)
                self.assertEqual(args[-2:], ["--diff", HEAD])

    def test_expensive_tests_require_a_same_repository_promotion_pr(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        plan = workflow.split("\n  test-plan:\n", 1)[1].split("\n  supply-chain:\n", 1)[0]
        script = textwrap.dedent(plan.split("        run: |\n", 1)[1])
        routes = [
            ("pull_request", "feature", "dev", "OpenRAE/runtime", False),
            ("pull_request", "dev", "main", "OpenRAE/runtime", True),
            ("pull_request", "feature", "main", "OpenRAE/runtime", False),
            ("pull_request", "dev", "dev", "OpenRAE/runtime", False),
            ("pull_request", "dev", "main", "contributor/runtime", False),
            ("push", "dev", "main", "OpenRAE/runtime", False),
            ("push", "", "", "", False),
            ("workflow_dispatch", "dev", "main", "OpenRAE/runtime", False),
            ("merge_group", "dev", "main", "OpenRAE/runtime", False),
        ]
        for event, head, base, repository, promotion in routes:
            with self.subTest(event=event, head=head, base=base, repository=repository):
                with tempfile.TemporaryDirectory() as directory:
                    output = Path(directory) / "output"
                    subprocess.run(
                        ["bash", "-c", script],
                        env={
                            "PATH": os.defpath,
                            "EVENT_NAME": event,
                            "HEAD_REF": head,
                            "BASE_REF": base,
                            "HEAD_REPOSITORY": repository,
                            "GITHUB_REPOSITORY": "OpenRAE/runtime",
                            "GITHUB_OUTPUT": str(output),
                        },
                        check=True,
                        capture_output=True,
                    )
                    modes = json.loads(output.read_text().removeprefix("modes="))
                expected = ["coverage"]
                if promotion:
                    expected += ["race-control", "race-other", "mutation"]
                self.assertEqual(modes, expected)

    def test_verify_refuses_failed_or_missing_test_results(self):
        gate = self.release_job("ci.yml", "verify")
        script = textwrap.dedent(gate.split("        run: |\n", 1)[1])
        for plan, checks, sonar, passes in [
            ("success", "success", "skipped", False),
            ("success", "success", "success", True),
            ("failure", "success", "skipped", False),
            ("success", "failure", "skipped", False),
            ("success", "skipped", "skipped", False),
            ("success", "cancelled", "skipped", False),
            ("success", "success", "failure", False),
            ("success", "success", "cancelled", False),
            ("success", "success", "", False),
        ]:
            with self.subTest(plan=plan, checks=checks, sonar=sonar):
                result = subprocess.run(
                    ["bash", "-e", "-c", script],
                    env={"PLAN": plan, "CHECKS": checks, "SONAR": sonar, "FUZZ": "success",
                         "EVENT_NAME": "pull_request", "RELEASE_BUILD": "success", "RELEASE_ADMIT": "skipped"},
                    capture_output=True,
                    check=False,
                )
                self.assertEqual(result.returncode == 0, passes)

    def test_verify_requires_applicable_release_results(self):
        gate = self.release_job("ci.yml", "verify")
        script = textwrap.dedent(gate.split("        run: |\n", 1)[1])
        for event in ["pull_request", "push", "workflow_dispatch"]:
            for build, admit in [("success", "success"), ("failure", "success"),
                                 ("skipped", "success"), ("cancelled", "success"),
                                 ("", "success"), ("success", "failure"),
                                 ("success", "skipped"), ("success", "cancelled"), ("success", "")]:
                env = {"PLAN": "success", "CHECKS": "success", "SONAR": "success", "FUZZ": "success",
                       "EVENT_NAME": event, "RELEASE_BUILD": build, "RELEASE_ADMIT": admit}
                result = subprocess.run(["bash", "-e", "-c", script], env=env,
                                        capture_output=True, check=False)
                expected = event == "workflow_dispatch" or (build == "success" and
                           (event == "pull_request" or admit == "success"))
                self.assertEqual(result.returncode == 0, expected, (event, build, admit))

    def test_verify_requires_fuzz_success_on_every_event(self):
        job = self.release_job("ci.yml", "verify")
        self.assertIn("fuzz", re.search(r"needs: \[(.*?)\]", job)[1])
        self.assertIn("if: always()", job)
        self.assertIn("FUZZ: ${{ needs.fuzz.result }}", job)
        script = textwrap.dedent(job.split("        run: |\n", 1)[1])
        for event in ["pull_request", "push", "workflow_dispatch"]:
            for status in ["success", "failure", "skipped", "cancelled", ""]:
                with self.subTest(event=event, fuzz=status):
                    result = subprocess.run(["bash", "-e", "-c", script],
                                            env={"PLAN": "success", "CHECKS": "success",
                                                 "SONAR": "success", "FUZZ": status,
                                                 "EVENT_NAME": event, "RELEASE_BUILD": "success",
                                                 "RELEASE_ADMIT": "success"},
                                            capture_output=True, check=False)
                    self.assertEqual(result.returncode == 0, status == "success")

    def test_fuzz_blocks_release_on_every_event(self):
        for name in ["release-build", "release-admit"]:
            job = self.release_job("ci.yml", name)
            self.assertIn("fuzz", re.search(r"needs: \[(.*?)\]", job)[1])
            for event in ["pull_request", "push", "workflow_dispatch"]:
                for status in ["success", "failure", "skipped", "cancelled", ""]:
                    with self.subTest(job=name, event=event, fuzz=status):
                        values = {"needs." + producer + ".result": "success" for producer in
                                  ["test-plan", "supply-chain", "python-compatibility",
                                   "runtime-checks", "sonar", "release-build"]}
                        values.update({"needs.fuzz.result": status, "github.event_name": event,
                                       "github.repository": "OpenRAE/runtime", "github.ref_protected": True,
                                       "github.ref": "refs/heads/dev", "github.sha": HEAD,
                                       "github.workflow_sha": HEAD})
                        applies = event == "push" or (name == "release-build" and event == "pull_request")
                        self.assertEqual(self.condition_passes(job, values), applies and status == "success")

    def test_all_module_lanes_use_checked_selection(self):
        make = (ROOT / "Makefile").read_text()
        self.assertIn("module-inventory:", make)
        self.assertIn("check-module-inventory.sh", make)
        self.assertIn(".tools/verification-modules.json", make)
        self.assertIn(".tools/osv-modules.json", make)
        for target in ["build", "lint", "format", "check", "regression",
                       "test-race-other-ci", "test-coverage-ci", "mutation", "fuzz-ci"]:
            with self.subTest(target=target):
                body = make.split("\n" + target + ":", 1)[1].split("\n\n", 1)[0]
                self.assertIn("module-inventory", body)
                self.assertIn("MODULE_DIRS", body)
        self.assertIn('--config "$(CURDIR)/implementations/.gremlins.yaml"', make)
        self.assertIn("tooling-cover.out", make)
        self.assertIn("check-runtime-test-results.sh", make)

    def test_ci_requires_inventory_reports_and_sandbox(self):
        ci = (ROOT / ".github/workflows/ci.yml").read_text()
        self.assertIn("make module-inventory", ci)
        self.assertIn(".tools/osv-modules.json", ci)
        self.assertIn('"$module/go.mod"', ci)
        self.assertIn("RAES_REQUIRE_SANDBOX: \"1\"", ci)
        self.assertIn("apparmor_parser --replace /usr/share/apparmor/extra-profiles/bwrap-userns-restrict", ci)
        self.assertIn("bash tools/check-crossing-evidence.sh", ci)
        self.assertIn("for script in tools/test-*.sh", ci)
        self.assertIn("crossing-evidence", ci)
        self.assertIn(".tools/tooling-cover.out", ci)
        self.assertIn("make fuzz-ci", ci)
        self.assertNotIn("if-no-files-found: warn", ci)

    def test_every_go_install_checks_the_locked_archive(self):
        for name in ["ci.yml", "codeql.yml"]:
            with self.subTest(workflow=name):
                workflow = (ROOT / ".github/workflows" / name).read_text()
                self.assertEqual(workflow.count('tar -xzf "$RUNNER_TEMP/go.tar.gz"'),
                                 workflow.count('bash tools/build-checks.sh --verify-go-archive "$RUNNER_TEMP/go.tar.gz"'))
                self.assertNotIn("174b28eaedab04ef", workflow)

    def test_analysis_covers_both_modules(self):
        codeql = (ROOT / ".github/workflows/codeql.yml").read_text()
        self.assertIn("make module-inventory", codeql)
        self.assertIn(".tools/verification-modules.json", codeql)
        sonar = (ROOT / "sonar-project.properties").read_text()
        for key in ["sonar.sources", "sonar.tests"]:
            self.assertIn(key + "=implementations/go,implementations/tooling/go,tools\n", sonar)
        for key in ["sonar.exclusions", "sonar.test.inclusions"]:
            patterns = next(line.split("=", 1)[1].split(",") for line in sonar.splitlines()
                            if line.startswith(key + "="))
            for pattern in ["tools/test_*.py", "tools/test-*.sh"]:
                self.assertIn(pattern, patterns)
        self.assertIn(".tools/tooling-cover.out", sonar)

    def test_codeql_build_uses_each_module_and_stops_on_failure(self):
        workflow = (ROOT / ".github/workflows/codeql.yml").read_text()
        step = workflow.split("      - name: Build Go\n", 1)[1].split("      - name:", 1)[0]
        script = textwrap.dedent(step.split("        run: |\n", 1)[1])
        modules = ["implementations/go", "implementations/tooling/go"]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / ".tools").mkdir()
            (root / ".tools/verification-modules.json").write_text(
                json.dumps([{"dir": module} for module in modules]))
            for module in modules:
                (root / module).mkdir(parents=True)
            bin_dir = root / "bin"
            bin_dir.mkdir()
            make = bin_dir / "make"
            make.write_text('#!/bin/bash\nprintf \'%s\\n\' "$*" > "$MAKE_LOG"\n'
                            '[[ "$*" == module-inventory ]]\n')
            make.chmod(0o755)
            go = bin_dir / "go"
            go.write_text('#!/bin/bash\nprintf \'%s\\t%s\\n\' "$PWD" "$*" >> "$BUILD_LOG"\n'
                          'if [[ "$PWD" == "$FAIL_MODULE" ]]; then exit 23; fi\n')
            go.chmod(0o755)
            build_log = root / "build.log"
            make_log = root / "make.log"
            for failure in [None, *modules]:
                with self.subTest(failing_module=failure):
                    build_log.write_text("")
                    make_log.write_text("")
                    result = subprocess.run(
                        ["bash", "-c", script], cwd=root,
                        env={"PATH": str(bin_dir) + os.pathsep + os.defpath,
                             "BUILD_LOG": str(build_log), "MAKE_LOG": str(make_log),
                             "FAIL_MODULE": str(root / failure) if failure else ""},
                        capture_output=True, text=True, check=False)
                    self.assertEqual(result.returncode, 23 if failure else 0, result.stderr)
                    self.assertEqual(make_log.read_text(), "module-inventory\n")
                    built = modules[:modules.index(failure) + 1] if failure else modules
                    self.assertEqual(build_log.read_text().splitlines(),
                                     [str(root / module) + "\tbuild ./..." for module in built])

    def test_local_test_and_design_acceptance_select_both_modules(self):
        make = (ROOT / "Makefile").read_text()
        self.assertIn("TEST_MODULE", make)
        adapter = (ROOT / "tools/design-acceptance.sh").read_text()
        self.assertIn("implementations/architecture.json", adapter)
        self.assertNotIn('"$file" != implementations/go/*_test.go', adapter)

    def test_build_and_lint_use_each_checked_module_and_retain_reports(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "tools").mkdir()
            shutil.copy(ROOT / "Makefile", root)
            shutil.copy(ROOT / "tools/check-module-inventory.sh", root / "tools")
            modules = [{"dir": "implementations/go", "path": "example.org/product"},
                       {"dir": "implementations/tooling/go", "path": "example.org/tools"}]
            for module in modules:
                folder = root / module["dir"]
                folder.mkdir(parents=True)
                (folder / "go.mod").write_text("module " + module["path"] + "\n")
            (root / "implementations/architecture.json").write_text(json.dumps({"modules": modules}))
            subprocess.run(["git", "init", "-q", directory], check=True)
            subprocess.run(["git", "-C", directory, "add", "implementations"], check=True)
            fake = root / "fake-go"
            fake.write_text('#!/bin/bash\nprintf \'%s\\n\' "$*"\n'
                            'if [[ $2 == "${UNTIDY_MODULE:-}" && $3 == mod && $4 == tidy ]]; then exit 1; fi\n')
            fake.chmod(0o755)
            result = subprocess.run(["make", "build", "GO=" + str(fake)], cwd=root,
                                    capture_output=True, text=True, check=False)
            self.assertEqual(result.returncode, 0, result.stderr)
            for module in modules:
                report = root / ".tools/reports" / module["dir"] / "build.txt"
                self.assertTrue(report.is_file(), str(report))
                self.assertIn("-C " + module["dir"] + " build ./...", report.read_text())
            (root / ".tools/bin").mkdir()
            shutil.copy(fake, root / ".tools/bin/golangci-lint")
            result = subprocess.run(["make", "lint", "GO=" + str(fake)], cwd=root,
                                    capture_output=True, text=True, check=False)
            self.assertEqual(result.returncode, 0, result.stderr)
            for module in modules:
                with self.subTest(module=module["dir"]):
                    report = root / ".tools/reports" / module["dir"] / "tidy.txt"
                    self.assertTrue(report.is_file(), str(report))
                    self.assertIn("-C " + module["dir"] + " mod tidy -diff", report.read_text())
                    result = subprocess.run(["make", "lint", "GO=" + str(fake)], cwd=root,
                                            env={**os.environ, "UNTIDY_MODULE": module["dir"]},
                                            capture_output=True, text=True, check=False)
                    self.assertNotEqual(result.returncode, 0, module["dir"])
            # A hidden module must stop execution before any build.
            hidden = root / "hidden"
            hidden.mkdir()
            (hidden / "go.mod").write_text("module example.org/hidden\n")
            subprocess.run(["git", "-C", directory, "add", "hidden"], check=True)
            result = subprocess.run(["make", "build", "GO=" + str(fake)], cwd=root,
                                    capture_output=True, text=True, check=False)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("Module inventory differs", result.stderr)

    def test_crossing_upload_selects_the_real_evidence_directory(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        self.assertIn("path: .tools/crossing-evidence.*", workflow)

    def test_design_acceptance_checks_module_and_file_boundaries(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "implementations").mkdir()
            modules = ["implementations/go", "implementations/tooling/go"]
            (root / "implementations/architecture.json").write_text(json.dumps({
                "modules": [{"dir": module} for module in modules]}))
            fake = root / "go"
            fake.write_text("#!/bin/bash\nprintf '%s\\n' '{\"Test\":\"TestSelected\",\"Action\":\"pass\"}'\n")
            fake.chmod(0o755)
            for module in modules:
                folder = root / module
                folder.mkdir(parents=True, exist_ok=True)
                (folder / "case_test.go").touch()
                result = subprocess.run(["bash", str(ROOT / "tools/design-acceptance.sh")],
                                        cwd=root, env={"PATH": directory + os.pathsep + os.defpath},
                                        input=json.dumps({"test_file": module + "/case_test.go",
                                                          "test_name": "TestSelected"}),
                                        capture_output=True, text=True, check=False)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(json.loads(result.stdout)["status"], "passed")
            outside = root / "outside_test.go"
            outside.touch()
            link = root / modules[1] / "link_test.go"
            link.symlink_to(outside)
            for file, name in [(modules[1] + "/link_test.go", "TestSelected"),
                               ("outside_test.go", "TestSelected"),
                               (modules[1] + "/case_test.go", "TestSelected;false")]:
                result = subprocess.run(["bash", str(ROOT / "tools/design-acceptance.sh")],
                                        cwd=root, env={"PATH": directory + os.pathsep + os.defpath},
                                        input=json.dumps({"test_file": file, "test_name": name}),
                                        capture_output=True, text=True, check=False)
                self.assertNotEqual(result.returncode, 0)

    def test_osv_requires_a_report_for_each_actual_target(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        step = workflow.split("      - name: Scan the Go dependency closure\n", 1)[1]
        script = textwrap.dedent(step.split("        run: |\n", 1)[1].split("      - name:", 1)[0])
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / ".tools").mkdir()
            modules = ["implementations/go", "implementations/tooling/go"]
            (root / ".tools/osv-modules.json").write_text(json.dumps([
                {"dir": module, "path": "example.org/" + str(index)}
                for index, module in enumerate(modules)]))
            scanner = root / "osv-scanner"
            scanner.write_text("#!/bin/bash\nif [[ $* == *tooling* ]]; then\n"
                               "  case $MODE in missing) exit 0;; failed) exit 1;; esac\n"
                               "fi\nprintf '%s\\n' '{}'\n")
            scanner.chmod(0o755)
            for mode, passes in [("valid", True), ("missing", False), ("failed", False)]:
                result = subprocess.run(["bash", "-c", script], cwd=root,
                                        env={"PATH": os.defpath, "RUNNER_TEMP": directory, "MODE": mode},
                                        capture_output=True, text=True, check=False)
                self.assertEqual(result.returncode == 0, passes, result.stderr)
                if passes:
                    for module in modules:
                        self.assertTrue((root / ".tools/osv" / module / "report.json").is_file())

    def release_job(self, workflow, job):
        text = (ROOT / ".github/workflows" / workflow).read_text()
        return re.split(r"\n  [a-z][a-z-]*:\n", text.split("\n  " + job + ":\n", 1)[1])[0]

    def condition_passes(self, job, values):
        expression = re.search(r"(?ms)^    if: >-\n(.*?)(?=^    \S)", job).group(1)
        return self.expression_passes(expression, values)

    def expression_passes(self, expression, values):
        expression = re.sub(r"(?:needs|github)\.[A-Za-z0-9_.-]+",
                            lambda match: repr(values.get(match[0], "")), expression)
        expression = expression.replace("&&", " and ").replace("||", " or ")
        expression = expression.replace("always()", "True")
        return eval(" ".join(expression.split()), {"__builtins__": {}}, {})

    def test_release_requires_exact_candidate_and_all_producers(self):
        producers = ["test-plan", "supply-chain", "python-compatibility", "runtime-checks", "fuzz"]
        for name in ["release-build", "release-admit"]:
            job = self.release_job("ci.yml", name)
            required = producers + (["release-build"] if name == "release-admit" else [])
            for producer in required + ["sonar"]:
                self.assertIn(producer, re.search(r"needs: \[(.*?)\]", job)[1])
                self.assertIn("needs." + producer + ".result == 'success'", job)
            self.assertNotIn("title-guard", job)
            self.assertNotIn("body-guard", job)
            if name == "release-admit":
                self.assertIn("source-sha: ${{ github.sha }}", job)
            else:
                self.assertNotIn("source-sha:", job)
            for event in ["push", "pull_request"]:
                values = {"needs." + producer + ".result": "success"
                          for producer in required + ["sonar"]}
                values.update({"github.event_name": event, "github.repository": "OpenRAE/runtime",
                               "github.ref": "refs/heads/dev", "github.ref_protected": True,
                               "github.sha": HEAD, "github.workflow_sha": HEAD})
                applies = name == "release-build" or event == "push"
                self.assertEqual(self.condition_passes(job, values), applies)
                if applies:
                    for producer in required + ["sonar"]:
                        for status in ["failure", "skipped", "cancelled", ""]:
                            with self.subTest(job=name, event=event, producer=producer, status=status):
                                self.assertFalse(self.condition_passes(job, values | {
                                    "needs." + producer + ".result": status}))
        build_workflow = (ROOT / ".github/workflows/release-build.yml").read_text()
        self.assertNotIn("inputs.source-sha", build_workflow)
        self.assertIn("RELEASE_TAG: ${{ inputs.release-tag }}", build_workflow)
        self.assertNotIn("inputs.source-sha", build_workflow)
        self.assertNotIn("EVENT_SHA", build_workflow)
        for job_name in ["build", "check"]:
            job = self.release_job("release-build.yml", job_name)
            self.assertIn("ref: ${{ github.sha }}", job)
            self.assertIn("SOURCE_SHA: ${{ github.sha }}", job)
        check = self.release_job("release-build.yml", "check")
        self.assertIn("needs.build.result == 'success'", check)
        for workflow in ["release-build.yml", "go-release.yml"]:
            text = (ROOT / ".github/workflows" / workflow).read_text()
            self.assertNotIn("pattern:", text)
            self.assertNotIn("merge-multiple:", text)
            self.assertIn("artifact-ids:", text)

    def test_release_signing_requires_protected_push(self):
        for name in ["attest", "admit"]:
            job = self.release_job("go-release.yml", name)
            script = job.split("      - name: Require a protected runtime push\n", 1)[1]
            script = textwrap.dedent(script.split("        run: |\n", 1)[1].split("      - ", 1)[0])
            valid = {"PATH": os.defpath, "GITHUB_REPOSITORY": "OpenRAE/runtime",
                     "GITHUB_EVENT_NAME": "push", "GITHUB_REF": "refs/heads/dev",
                     "REF_PROTECTED": "true", "SOURCE_SHA": HEAD, "WORKFLOW_SHA": HEAD,
                     "GITHUB_SHA": HEAD}
            for key, bad in [(None, None), ("GITHUB_EVENT_NAME", "pull_request"),
                             ("GITHUB_REPOSITORY", "foreign/runtime"), ("REF_PROTECTED", "false"),
                             ("GITHUB_REF", "refs/heads/feature"), ("SOURCE_SHA", "b" * 40),
                             ("WORKFLOW_SHA", "b" * 40), ("GITHUB_SHA", "b" * 40)]:
                result = subprocess.run(["bash", "-c", script], env=valid | ({key: bad} if key else {}),
                                        capture_output=True, check=False)
                self.assertEqual(result.returncode == 0, key is None, result.stderr)
            condition_values = {"github.repository": "OpenRAE/runtime", "github.event_name": "push",
                                "github.ref_protected": True, "github.ref": "refs/heads/dev",
                                "github.sha": HEAD, "github.workflow_sha": HEAD,
                                "needs.attest.result": "success"}
            self.assertTrue(self.condition_passes(job, condition_values))
            for key, value in [("github.repository", "foreign/runtime"),
                               ("github.event_name", "pull_request"), ("github.ref_protected", False),
                               ("github.ref", "refs/heads/feature"), ("github.workflow_sha", "b" * 40)]:
                self.assertFalse(self.condition_passes(job, condition_values | {key: value}))
            if name == "admit":
                for status in ["failure", "skipped", "cancelled", ""]:
                    self.assertFalse(self.condition_passes(job, condition_values | {"needs.attest.result": status}))
            self.assertIn("github.ref_protected", job)
            self.assertIn("github.sha == github.workflow_sha", job)
        build = (ROOT / ".github/workflows/release-build.yml").read_text()
        self.assertNotIn(": write", build)
        self.assertNotIn("secrets", build)
        attest = self.release_job("go-release.yml", "attest")
        self.assertIn("id-token: write", attest)
        self.assertIn("attestations: write", attest)
        self.assertIn("build-release.sh predicate", attest)
        self.assertNotRegex(attest, r"build-release.sh (build|check)")
        self.assertNotIn(": write", self.release_job("go-release.yml", "admit"))

    def test_every_release_rebuild_installs_the_pinned_sbom_tools(self):
        for name in [".github/workflows/release-build.yml", ".github/workflows/go-release.yml"]:
            workflow = (ROOT / name).read_text()
            rebuilds = list(re.finditer(r"build-release\.sh (?:build|check|verify) ", workflow))
            self.assertTrue(rebuilds)
            for rebuild in rebuilds:
                with self.subTest(workflow=name, command=rebuild[0]):
                    job = re.split(r"\n  [a-z-]+:\n", workflow[:rebuild.start()])[-1]
                    self.assertIn("bash tools/build-checks.sh --sbom-tools", job)

    def test_release_check_examines_source_licences_and_consumer_use(self):
        check = self.release_job("release-build.yml", "check")
        self.assertIn("grant check --config implementations/tooling/release/grant.yaml", check)
        self.assertIn("bash tools/check-source-licenses.sh", check)
        self.assertIn("bash tools/check-consumer.sh", check)

    def test_release_candidate_guard_checks_the_actual_checkout(self):
        job = self.release_job("release-build.yml", "build")
        script = textwrap.dedent(job.split("      - name: Build the exact event candidate\n", 1)[1]
                                .split("        run: |\n", 1)[1].split("      - uses:", 1)[0])
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "tools").mkdir()
            (root / "tools/build-release.sh").write_text('printf "%s\\n" "$@" > "$RUNNER_TEMP/called"\n')
            (root / "candidate").symlink_to(ROOT, target_is_directory=True)
            sha = subprocess.check_output(["git", "-C", str(ROOT), "rev-parse", "HEAD"], text=True).strip()
            valid = {"PATH": os.defpath, "GITHUB_WORKSPACE": directory, "RUNNER_TEMP": directory,
                     "SOURCE_SHA": sha, "RELEASE_TAG": "implementations/go/v0.0.0"}
            for changed in [{}, {"SOURCE_SHA": HEAD}, {"SOURCE_SHA": "--help"},
                            {"SOURCE_SHA": "a" * 39}, {"SOURCE_SHA": "A" * 40}]:
                called = root / "called"
                called.unlink(missing_ok=True)
                result = subprocess.run(["bash", "-c", script], cwd=root, env=valid | changed,
                                        capture_output=True, check=False)
                self.assertEqual(result.returncode == 0, not changed)
                self.assertEqual(called.exists(), not changed)
            # Controlled removal must expose the missing checkout protection.
            unguarded = script.replace('test "$(git -C candidate rev-parse HEAD)" = "$SOURCE_SHA"', "true")
            result = subprocess.run(["bash", "-c", unguarded], cwd=root,
                                    env=valid | {"SOURCE_SHA": HEAD},
                                    capture_output=True, check=False)
            self.assertEqual(result.returncode, 0)

    def test_release_without_python_or_monorepo(self):
        for path in [".github/workflows/release-build.yml", ".github/workflows/go-release.yml"]:
            text = (ROOT / path).read_text()
            self.assertNotRegex(text, r"(?i)python|setup-uv|\buv\b|OpenRAE/rae|sibling")
        setup = self.release_job("release-build.yml", "build")
        self.assertIn("--verify-go-archive", setup)
        self.assertIn("bwrap --unshare-all", setup)
        self.assertIn("GOMODCACHE=", setup)
        self.assertIn("mktemp -d", setup)

    def test_publication_requires_exact_admission_and_separate_authorization(self):
        production = (ROOT / ".github/workflows/go-release.yml").read_text()
        self.assertIn('--release-id "$RELEASE_ID" --launch', production)
        self.assertIn('--emit-admission', production)
        authorize = self.release_job("ci.yml", "publication-authorized")
        self.assertIn("needs: [verify, release-build, release-admit]", authorize)
        self.assertIn("inputs.publish && github.ref == 'refs/heads/main' && github.ref_protected", authorize)
        self.assertIn('.release.source_sha == $sha', authorize)
        self.assertIn("jq '{release, assets, draft: true}'", authorize)
        publisher = self.release_job("go-publish.yml", "publish-github")
        self.assertIn("github.ref_protected", publisher)
        self.assertIn('--admission', publisher)
        self.assertIn('--authorization', publisher)
        self.assertIn('--retained-root', publisher)
        self.assertNotIn('build-release.sh build', publisher)
        release = (ROOT / ".github/workflows/release-please.yml").read_text()
        self.assertIn('test "${RELEASE_SHA}" = "${WORKFLOW_SHA}"', release)
        self.assertIn("needs.release-go.outputs.published == 'true'", release)
        config = json.loads((ROOT / "release-please-config.json").read_text())
        self.assertTrue(config["draft"])
        self.assertFalse(config["force-tag-creation"])
        self.assertEqual(config["packages"]["."]["initial-version"], "0.1.0")

    def run_gate(self, reviews, *, queue=False, author="contributor", base="dev",
                 branch="feature", repository="OpenRAE/runtime"):
        workflow = (ROOT / ".github/workflows/maintainer-gate.yml").read_text()
        script = textwrap.dedent(workflow.split("        run: |\n", 1)[1])
        with tempfile.TemporaryDirectory() as directory:
            fake = Path(directory) / "gh"
            fake.write_text(
                "#!/usr/bin/python3\n"
                "import json, os, sys\n"
                "route = next(arg for arg in sys.argv if arg.startswith('repos/'))\n"
                "key = 'REVIEWS' if '/reviews?' in route else 'PULL'\n"
                "print(os.environ[key])\n"
            )
            fake.chmod(0o755)
            return subprocess.run(
                ["bash", "-c", script],
                env={
                    "PATH": directory + os.pathsep + os.defpath,
                    "REPOSITORY": "OpenRAE/runtime",
                    "MAINTAINER": "Brad-Edwards",
                    "PR_NUMBER": "" if queue else "7",
                    "QUEUE_REF": "refs/heads/gh-readonly-queue/" + base + "/pr-7-" + "c" * 40,
                    "PULL": json.dumps({"user": {"login": author}, "base": {"ref": base},
                                        "head": {"sha": HEAD, "ref": branch,
                                                 "repo": {"full_name": repository}}}),
                    "REVIEWS": json.dumps([reviews]),
                },
                text=True,
                capture_output=True,
                check=False,
            )

    def test_approval_is_bound_to_current_head(self):
        for queue in [False, True]:
            with self.subTest(queue=queue):
                self.assertEqual(self.run_gate([review()], queue=queue).returncode, 0)
                self.assertNotEqual(
                    self.run_gate([review(commit="b" * 40)], queue=queue).returncode, 0
                )

    def test_latest_decision_controls_admission(self):
        for state in ["CHANGES_REQUESTED", "DISMISSED"]:
            with self.subTest(state=state):
                self.assertNotEqual(self.run_gate([review(), review(state)]).returncode, 0)
        self.assertEqual(self.run_gate([review(), review("COMMENTED")]).returncode, 0)

    def test_approval_must_identify_the_maintainer_and_commit(self):
        for reviews in [[], [review(user="contributor")], [review(commit=None)]]:
            with self.subTest(reviews=reviews):
                self.assertNotEqual(self.run_gate(reviews).returncode, 0)

    def test_maintainer_can_deliver_own_change(self):
        self.assertEqual(self.run_gate([], author="Brad-Edwards").returncode, 0)

    def test_main_requires_this_repositorys_dev_branch(self):
        for queue in [False, True]:
            for author in ["Brad-Edwards", "contributor"]:
                for branch, repository, accepted in [
                    ("dev", "OpenRAE/runtime", True),
                    ("feature", "OpenRAE/runtime", False),
                    ("dev", "contributor/runtime", False),
                    ("dev", None, False),
                    (None, "OpenRAE/runtime", False),
                ]:
                    with self.subTest(queue=queue, author=author, branch=branch,
                                      repository=repository):
                        result = self.run_gate([review()], queue=queue, author=author,
                                               base="main", branch=branch, repository=repository)
                        self.assertEqual(result.returncode == 0, accepted)
                        if not accepted:
                            self.assertIn("Send fixes to dev first", result.stderr)

    def test_main_gate_rechecks_a_changed_target_branch(self):
        workflow = (ROOT / ".github/workflows/maintainer-gate.yml").read_text()
        self.assertIn("types: [opened, edited, synchronize, reopened, ready_for_review]", workflow)

    def test_sonar_trust_condition_and_join_fail_closed(self):
        scan = self.release_job("ci.yml", "sonar-scan")
        join = self.release_job("ci.yml", "sonar")
        self.assertIn("needs: runtime-checks", scan)
        self.assertNotIn("environment:", scan)
        self.assertNotIn("continue-on-error", scan)
        self.assertIn("SonarSource/sonarqube-scan-action@df8fcbf68e4d0aa897a60b23717c13dec6bfe079", scan)
        self.assertIn("SONAR_TOKEN: ${{ secrets.SONAR_TOKEN }}", scan)
        self.assertIn("needs: sonar-scan", join)
        self.assertIn("if: always()", join)
        self.assertIn("SONAR_OUTCOME: ${{ needs.sonar-scan.result }}", join)
        required = re.search(r"(?ms)^          SONAR_REQUIRED: >-\n(.*?)(?=^        run:)", join)[1]
        required = required.strip().removeprefix("${{").removesuffix("}}")
        script = textwrap.dedent(join.split("        run: |\n", 1)[1])
        routes = [
            ("pull_request", "refs/pull/21/merge", "OpenRAE/runtime", "contributor", True),
            ("pull_request", "refs/pull/21/merge", "fork/runtime", "contributor", False),
            ("pull_request", "refs/pull/21/merge", "OpenRAE/runtime", "dependabot[bot]", False),
            ("push", "refs/heads/dev", "", "contributor", True),
            ("push", "refs/heads/main", "", "contributor", True),
            ("push", "refs/heads/feature", "", "contributor", False),
            ("workflow_dispatch", "refs/heads/dev", "", "contributor", False),
        ]
        for event, ref, repository, actor, expected in routes:
            values = {"github.event_name": event, "github.ref": ref,
                      "github.event.pull_request.head.repo.full_name": repository,
                      "github.repository": "OpenRAE/runtime", "github.actor": actor}
            with self.subTest(event=event, ref=ref, repository=repository, actor=actor):
                self.assertEqual(self.condition_passes(scan, values), expected)
                self.assertEqual(self.expression_passes(required, values), expected)
                for outcome in ["success", "skipped", "cancelled", "failure", "", "timed_out"]:
                    with self.subTest(outcome=outcome):
                        result = subprocess.run(
                            ["bash", "-e", "-c", script], capture_output=True, check=False,
                            env={"SONAR_REQUIRED": str(expected).lower(), "SONAR_OUTCOME": outcome})
                        self.assertEqual(result.returncode == 0,
                                         outcome == ("success" if expected else "skipped"))

    def test_only_sonar_scan_can_read_a_secret(self):
        readers = []
        for path in (ROOT / ".github/workflows").glob("*.yml"):
            workflow = path.read_text()
            self.assertNotIn("pull_request_target", workflow)
            job = None
            for line in workflow.splitlines():
                match = re.fullmatch(r"  ([a-z][a-z-]*):", line)
                if match:
                    job = match[1]
                if re.search(r"\bsecrets(?:\.|\[|\s*:)", line):
                    readers.append((path.name, job, line.strip()))
        self.assertCountEqual(readers, [("ci.yml", "sonar-scan", "SONAR_TOKEN: ${{ secrets.SONAR_TOKEN }}"), ("release-please.yml", "release-go", "secrets:"), ("release-please.yml", "release-go", "SONAR_TOKEN: ${{ secrets.SONAR_TOKEN }}"), ("ci.yml", None, "secrets:")])

    def test_verify_requires_sonar_success_on_every_event(self):
        gate = self.release_job("ci.yml", "verify")
        self.assertIn("if: always()", gate)
        self.assertIn("SONAR: ${{ needs.sonar.result }}", gate)
        script = textwrap.dedent(gate.split("        run: |\n", 1)[1])
        for event in ["pull_request", "push", "workflow_dispatch"]:
            for outcome in ["success", "skipped", "cancelled", "failure", ""]:
                with self.subTest(event=event, outcome=outcome):
                    result = subprocess.run(
                        ["bash", "-e", "-c", script], capture_output=True, check=False,
                        env={"PLAN": "success", "CHECKS": "success", "SONAR": outcome, "FUZZ": "success",
                             "EVENT_NAME": event, "RELEASE_BUILD": "success", "RELEASE_ADMIT": "success"})
                    self.assertEqual(result.returncode == 0, outcome == "success")

    def test_fuzz_runs_separately_on_each_ci_event(self):
        ci = (ROOT / ".github/workflows/ci.yml").read_text()
        fuzz = self.release_job("ci.yml", "fuzz")
        self.assertIn("run: make fuzz-ci", fuzz)
        self.assertNotRegex(fuzz, r"(?m)^    (?:if|needs):")
        self.assertNotIn("make fixtures", fuzz)
        self.assertIn("--verify-go-archive", fuzz)
        self.assertIn("if: always()", fuzz)
        self.assertIn("path: .tools/fuzz", fuzz)
        self.assertIn("include-hidden-files: true", fuzz)
        self.assertIn("if-no-files-found: error", fuzz)
        self.assertEqual(ci.count("run: make fuzz-ci"), 1)
        self.assertNotIn("make fuzz-ci", self.release_job("ci.yml", "runtime-checks"))

    def test_pr_guards_run_apart_from_ci(self):
        ci = (ROOT / ".github/workflows/ci.yml").read_text()
        self.assertNotIn("edited", ci)
        for name, job, permissions in [
            ("pr-title-lint", "title-guard", ["contents", "pull-requests"]),
            ("pr-body-policy", "body-guard", ["contents", "issues", "pull-requests"]),
        ]:
            workflow = (ROOT / ".github/workflows" / (name + ".yml")).read_text()
            self.assertNotIn(job, ci)
            self.assertIn("types: [opened, edited, synchronize, reopened]", workflow)
            self.assertIn("branches: [dev, main]", workflow)
            self.assertIn("merge_group:\n    types: [checks_requested]", workflow)
            self.assertIn("group: " + name + "-${{ github.event.pull_request.number || github.ref }}", workflow)
            self.assertIn("cancel-in-progress: true", workflow)
            for permission in permissions:
                self.assertIn("  " + permission + ": read", workflow)
            guard = self.release_job(name + ".yml", job)
            self.assertIn("jq -e '.pull_request'", guard)
            self.assertIn("gh api", guard)
            self.assertNotIn("actions/checkout", guard)

    def test_only_pull_request_ci_runs_cancel_previous_runs(self):
        ci = (ROOT / ".github/workflows/ci.yml").read_text()
        concurrency = ci.split("\nconcurrency:\n", 1)[1].split("\njobs:", 1)[0]
        self.assertIn("group: ci-${{ github.ref }}", concurrency)
        expression = re.search(r"cancel-in-progress: \$\{\{ (.*?) \}\}", concurrency)[1]
        for event in ["pull_request", "push", "workflow_dispatch", "merge_group"]:
            self.assertEqual(self.expression_passes(expression, {"github.event_name": event}),
                             event == "pull_request")

    def test_scorecard_uses_the_sdl_pins_and_permissions(self):
        workflow = (ROOT / ".github/workflows/scorecard.yml").read_text()
        self.assertIn("branch_protection_rule:", workflow)
        self.assertIn('cron: "17 3 * * 1"', workflow)
        self.assertIn("branches: [main]", workflow)
        self.assertNotIn("paths-ignore", workflow)
        self.assertIn("permissions: {}", workflow)
        for permission in ["contents: read", "security-events: write", "id-token: write"]:
            self.assertIn(permission, workflow)
        for action in ["step-security/harden-runner@a0aec960f8e7f7f2a0335a089fb53d28a4bedeab",
                       "ossf/scorecard-action@23f22cd43608bae7a1f1fa2603d7314dee9538a5",
                       "github/codeql-action/upload-sarif@536ab0cf61cdc964bbc218ac93b5274e7c297b2c"]:
            self.assertIn(action, workflow)

    def test_dependabot_targets_dev_and_keeps_governed_pins(self):
        config = (ROOT / ".github/dependabot.yml").read_text()
        updates = config.split("  - package-ecosystem: ")[1:]
        self.assertEqual(len(updates), 3)
        expected = [("github-actions", "/"), ("gomod", "/implementations/go"),
                    ("gomod", "/implementations/tooling/go")]
        for update, (ecosystem, directory) in zip(updates, expected):
            self.assertTrue(update.startswith('"' + ecosystem + '"\n'))
            self.assertIn('directory: "' + directory + '"', update)
            self.assertIn('target-branch: "dev"', update)
            self.assertIn('interval: "weekly"', update)
            self.assertIn("open-pull-requests-limit: 5", update)
            self.assertIn('patterns: ["*"]', update)
            if ecosystem == "gomod":
                self.assertIn('update-types: ["minor", "patch"]', update)
                self.assertIn('dependency-name: "github.com/OpenRAE/rae*"', update)


if __name__ == "__main__":
    unittest.main()
