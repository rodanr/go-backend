#!/usr/bin/env bash
# Proves the module scaffolder end to end in a scratch copy of the project:
# scaffold a module, wire it into bootstrap, regenerate code, then build it and run
# its generated tests plus the architecture rules. Needs Docker for the database tests.
set -euo pipefail
cd "$(dirname "$0")/.."

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
rsync -a --exclude .git --exclude bin --exclude tmp ./ "$work"/
cd "$work"

echo "==> scaffold"
go run ./tools/newmodule --name projects --singular project --apply >/dev/null

echo "==> wire into bootstrap (the manual step, automated for the test)"
python3 - <<'PY'
import re
p = "internal/bootstrap/app.go"
s = open(p).read()
mod = re.search(r'^module (\S+)', open("go.mod").read(), re.M).group(1)
s = s.replace('\tnoteshandler "', f'\tprojectshandler "{mod}/internal/projects/handler"\n\tnoteshandler "', 1)
s = s.replace("\t*notesAPI\n", "\t*notesAPI\n\t*projectsAPI\n", 1)
s = s.replace("\tnotesAPI    = noteshandler.Handler\n", "\tnotesAPI    = noteshandler.Handler\n\tprojectsAPI = projectshandler.Handler\n", 1)
s = s.replace("notesAPI: wireNotes(d)}", "notesAPI: wireNotes(d), projectsAPI: wireProjects(d)}", 1)
open(p, "w").write(s)
open("internal/bootstrap/wire_projects.go", "w").write(f"""package bootstrap

import (
	projectshandler "{mod}/internal/projects/handler"
	projectsrepo "{mod}/internal/projects/repository"
	projectssvc "{mod}/internal/projects/service"
)

// wireProjects builds the projects feature: repository -> service -> handler.
func wireProjects(d deps) *projectshandler.Handler {{
	svc := projectssvc.New(projectsrepo.New(d.pool, d.publisher), d.clock)
	return projectshandler.New(svc)
}}
""")
PY

echo "==> generate"
make gen >/dev/null
echo "==> build"
go build ./...
echo "==> architecture rules"
go test -count=1 ./internal/archtest/
echo "==> generated entity tests (no Docker)"
go test -count=1 -short ./internal/projects/...
if [ "${SKIP_DB:-}" != "1" ]; then
  echo "==> generated repository and use-case tests (real Postgres)"
  REQUIRE_DOCKER=1 go test -race -count=1 ./internal/projects/...
fi
echo "scaffold smoke passed"
