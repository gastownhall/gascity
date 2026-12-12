"""Recording Go CLI double for CI selection/exit-status tests, not a compiler.

The fixture package set comes from owned files. Controlled compile failures
only fire when the workflow selects their package for Windows in the right
phase. Real compiler, linker, Actions and merge-block evidence stays separate.
"""

import json
import os
from pathlib import Path
import shlex
import sys

config = json.loads(Path(os.environ["WINDOWS_GATE_FIXTURE"]).read_text())
root = Path(config["root"]).resolve()
scope = Path.cwd().resolve().relative_to(root).as_posix()
packages = config["packages"][scope][os.environ.get("GOOS", "")]
command, *arguments = sys.argv[1:]
arguments = shlex.split(os.environ.get("GOFLAGS", "")) + arguments
targets = []
take_value = False
for argument in arguments:
    argument = argument[1:] if argument.startswith("--") else argument
    if take_value:
        take_value = False
    elif argument in ("-o", "-run", "-exec", "-count", "-vet", "-tags", "-mod", "-modfile", "-overlay", "-toolexec", "-f"):
        take_value = True
    elif argument.startswith("-"):
        continue
    else:
        targets.append(argument)
if not targets:
    targets = ["."]

selected = set()
for target in targets:
    if target.startswith(config["module"]):
        target = "." + target[len(config["module"]):]
    if target in ("./...", "all"):
        selected.update(packages)
    elif target.endswith("/..."):
        prefix = target[:-4]
        selected.update(pkg for pkg in packages if pkg == prefix or pkg.startswith(prefix + "/"))
    elif target in packages:
        selected.add(target)
    else:
        sys.exit("Go CLI fixture received an unknown target: " + target)

result = {
    "scope": scope,
    "goos": os.environ.get("GOOS", ""),
    "command": command,
    "arguments": arguments,
    "selected": sorted(selected),
}
with open(config["log"], "a", encoding="utf-8") as handle:
    handle.write(json.dumps(result) + "\n")

if command == "list":
    for package in sorted(selected):
        print(config["module"] + package.removeprefix("."))
elif command not in ("build", "test"):
    sys.exit("Go CLI fixture received an unknown command: " + command)
elif (
    scope == "."
    and result["goos"] == "windows"
    and command == config["failure_phase"]
    and config["new_package"] in selected
):
    sys.exit("controlled Windows compile fixture: " + config["failure_file"] + ": undefined: WindowsGateFixtureMissing")
