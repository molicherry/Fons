"""Review Go installer events without exposing child output or importing either installer."""

import json
import re
import subprocess

CUTS = ["after-copy", "after-migration", "after-publish", "before-publish", "removing"]


class EventError(ValueError):
    """The message contains only known test labels, source positions and error classes."""


def require(ok, message):
    if not ok:
        raise EventError(message)


def check_processes(result, tools):
    """Validate one complete go test invocation. Never log the child output."""
    package = "fons.dev/fons/tools/internal/install"
    parent = "TestProcessRecovery"
    children = {parent + "/" + p for p in CUTS}
    stack, passed = [], set()
    started = complete = False
    waits = {"access": 0, "sharing": 0}
    phase = ""
    site = category = "unknown"
    for line in result.stdout.splitlines():
        try:
            row = json.loads(line)
        except (ValueError, RecursionError):
            raise EventError("invalid installer test event") from None
        require(isinstance(row, dict) and not complete, "unexpected installer test event")
        action, test = row.get("Action"), row.get("Test")
        require(row.get("Package") == package and (test is None or test == parent or
                isinstance(test, str) and test in children), "unexpected installer test identity")
        if not started:
            require(action == "start" and test is None, "installer test did not start")
            started = True
        elif action == "output":
            # Child stderr, paths and startup responses can contain private data.
            if not stack or stack[-1] != test or not isinstance(row.get("Output"), str):
                continue
            detail = row["Output"]
            match = re.match(r"^\s+manager_test\.go:([1-9][0-9]{0,4}): ", detail)
            if match:
                number = int(match[1])
                src = tools / "internal/install/manager_test.go"
                if number <= len(src.read_bytes().splitlines()):
                    detail = detail[match.end():].rstrip()
                    if detail in ("publish-root-access", "publish-root-sharing"):
                        waits[detail.removeprefix("publish-root-")] += 1
                        continue
                    site = "manager_test.go:" + str(number)
                    phase = ""
                    category = "unknown"
                    for prefix, name in (("create private root:", "create-root"),
                                         ("identify private root:", "identify-root"),
                                         ("prepare first slot: flush slot:", "flush-slot"),
                                         ("prepare first slot: flush slots directory:", "flush-slots"),
                                         ("prepare first slot: publish selection:", "publish-selection"),
                                         ("prepare first slot: selection published,", "sync-selection"),
                                         ("prepare first slot: initial open:", "first-open"),
                                         ("prepare first slot: restart:", "restart"),
                                         ("prepare first slot:", "prepare"),
                                         ("inspect first slot:", "inspect"),
                                         ("close maintenance lock:", "close-lock"),
                                         ("publish installation:", "publish-root"),
                                         ("installation published,", "sync-parent")):
                        if detail.startswith(prefix):
                            phase = " " + name
                            break
            for message, label in (("being used by another process", "sharing"),
                                   ("Access is denied", "access"), ("context deadline exceeded", "deadline"),
                                   ("expected same application and next revision", "revision"),
                                   ("invalid local entry", "entry"), ("busy or unavailable lock", "lock"),
                                   ("unsafe installation owner or DACL", "owner"), ("unsafe lock", "unsafe-lock"),
                                   ("application startup probe failed", "startup"),
                                   ("probe identity mismatch", "identity"), ("TempDir RemoveAll", "cleanup")):
                if message in detail:
                    category = label
                    break
        elif action == "run":
            require((not stack and test == parent or stack == [parent] and test in children)
                    and test not in passed, "duplicate or misplaced installer test")
            stack.append(test)
            phase = ""
            site = category = "unknown"
        elif action in ("fail", "skip"):
            point = test or "package"
            raise EventError(f"installer {action} {point} {site}{phase} {category}")
        else:
            require(action == "pass", "unexpected installer event")
            if test is None:
                require(not stack and passed == children | {parent}, "incomplete process cuts")
                complete = True
            else:
                require(stack and stack[-1] == test, "unmatched installer result")
                stack.pop()
                passed.add(test)
                phase = ""
                site = category = "unknown"
    require(result.returncode == 0 and complete, "installer test did not complete")
    return waits


def retained_failure(error, lifecycle, tools):
    """The fixed reference captures both streams but raises with stderr alone.

    Observe only its failed recovery command after it exits. Do not replace
    the command, run extra tests in its place, or expose any captured text.
    """
    call = error.__traceback__
    while call and call.tb_frame.f_code is not lifecycle.crash_checks.__code__:
        call = call.tb_next
    site = call.tb_next if call else None
    if not site or site.tb_next or site.tb_frame.f_code is not lifecycle.command.__code__:
        return None
    local = site.tb_frame.f_locals
    expected = ["go", "test", "-json", "-count=1", "-run", "^TestProcessRecovery$", "./internal/install"]
    result = local.get("proc")
    if (local.get("cwd") != tools or local.get("secret") is not False or local.get("fail") is not False
            or type(result) is not subprocess.CompletedProcess or result.args != expected
            or local.get("args") != expected or not result.returncode):
        return None
    if isinstance(result.stdout, bytes) and len(result.stdout) <= 1 << 20:
        try:
            check_processes(result, tools)
        except EventError as exc:
            return f"retained {exc}"
        except OSError:
            pass
    return "retained installer failed without a usable event stream"
