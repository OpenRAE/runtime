"""Focused regression tests for the repository workflow security controls."""

import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import textwrap
import unittest

ROOT = Path(__file__).resolve().parents[1]
HEAD = "a" * 40


def review(state="APPROVED", commit=HEAD, user="Brad-Edwards"):
    return {"user": {"login": user}, "state": state, "commit_id": commit}


class WorkflowSecurityTests(unittest.TestCase):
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
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        gate = workflow.split("\n  verify:\n", 1)[1].split("\n  title-guard:\n", 1)[0]
        script = textwrap.dedent(gate.split("        run: |\n", 1)[1])
        for plan, checks, sonar, passes in [
            ("success", "success", "skipped", True),
            ("success", "success", "success", True),
            ("failure", "success", "skipped", False),
            ("success", "failure", "skipped", False),
            ("success", "skipped", "skipped", False),
            ("success", "cancelled", "skipped", False),
            ("success", "success", "failure", False),
        ]:
            with self.subTest(plan=plan, checks=checks, sonar=sonar):
                result = subprocess.run(
                    ["bash", "-e", "-c", script],
                    env={"PLAN": plan, "CHECKS": checks, "SONAR": sonar},
                    capture_output=True,
                    check=False,
                )
                self.assertEqual(result.returncode == 0, passes)

    def run_gate(self, reviews, *, queue=False, author="contributor"):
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
                    "QUEUE_REF": "refs/heads/gh-readonly-queue/dev/pr-7-" + "c" * 40,
                    "PULL": json.dumps({"user": {"login": author}, "head": {"sha": HEAD}}),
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

    def test_repository_token_analysis_requires_protected_branch_push(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        sonar = workflow.split("\n  sonar:\n", 1)[1].split("\n  verify:\n", 1)[0]
        condition = re.search(r"^    if: (.+)$", sonar, re.MULTILINE)
        self.assertIsNotNone(condition)
        self.assertEqual(condition.group(1), "github.event_name == 'push'")
        self.assertRegex(sonar, r"(?m)^    environment: sonar$")
        self.assertRegex(workflow, r"  push:\n    branches: \[dev, main\]")
        # Every repository secret must stay in the guarded analysis job.
        self.assertEqual(workflow.count("secrets."), sonar.count("secrets."))


if __name__ == "__main__":
    unittest.main()
