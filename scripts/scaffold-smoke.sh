#!/usr/bin/env bash
# Proves the feature scaffolder end to end in a scratch copy of the project:
# scaffold a feature, wire it into bootstrap, regenerate code, then build it and run
# its generated tests plus the architecture rules. Needs Docker for the database tests.
set -euo pipefail
cd "$(dirname "$0")/.."

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
rsync -a --exclude .git --exclude bin --exclude tmp ./ "$work"/
cd "$work"

echo "==> scaffold"
go run ./tools/newfeature --name projects --singular project --apply >/dev/null

echo "==> wire into bootstrap (the manual step, automated for the test)"
python3 - <<'PY'
import re
p = "internal/bootstrap/app.go"
s = open(p).read()
mod = re.search(r'^module (\S+)', open("go.mod").read(), re.M).group(1)
s = s.replace('\tnoteshttp "', f'\tprojectshttp "{mod}/internal/features/projects/adapters/httpapi"\n\tnoteshttp "', 1)
s = s.replace("\t*notesAPI\n", "\t*notesAPI\n\t*projectsAPI\n", 1)
s = s.replace("\tnotesAPI    = noteshttp.Handler\n", "\tnotesAPI    = noteshttp.Handler\n\tprojectsAPI = projectshttp.Handler\n", 1)
s = s.replace("notesAPI: wireNotes(d)}", "notesAPI: wireNotes(d), projectsAPI: wireProjects(d)}", 1)
open(p, "w").write(s)
open("internal/bootstrap/wire_projects.go", "w").write(f"""package bootstrap

import (
	projectshttp "{mod}/internal/features/projects/adapters/httpapi"
	projectspg "{mod}/internal/features/projects/adapters/postgres"
	projectsworker "{mod}/internal/features/projects/adapters/worker"
	projectsapp "{mod}/internal/features/projects/app"
	projectscmd "{mod}/internal/features/projects/app/command"
	projectsqry "{mod}/internal/features/projects/app/query"
	"{mod}/internal/platform/cqrs"
)

func wireProjects(d deps) *projectshttp.Handler {{
	repo := projectspg.New(d.pool)
	application := projectsapp.Application{{
		Commands: projectsapp.Commands{{
			Create:     cqrs.DecorateCommandResult("projects.create", projectscmd.NewCreateHandler(repo, d.txMgr, d.publisher, d.clock), d.cqrs),
			Update:     cqrs.DecorateCommandResult("projects.update", projectscmd.NewUpdateHandler(repo, d.txMgr, d.publisher, d.clock), d.cqrs),
			Archive:    cqrs.DecorateCommand("projects.archive", projectscmd.NewArchiveHandler(repo, d.txMgr, d.publisher, d.clock), d.cqrs),
			EraseOwner: cqrs.DecorateCommand("projects.erase_owner", projectscmd.NewEraseOwnerHandler(repo), d.cqrs),
		}},
		Queries: projectsapp.Queries{{
			Get:  cqrs.DecorateQuery("projects.get", projectsqry.NewGetHandler(repo), d.cqrs),
			List: cqrs.DecorateQuery("projects.list", projectsqry.NewListHandler(repo), d.cqrs),
		}},
	}}
	projectsworker.Register(d.evReg, application.Commands)
	return projectshttp.New(application)
}}
""")
PY

echo "==> generate"
make gen >/dev/null
echo "==> build"
go build ./...
echo "==> architecture rules"
go test -count=1 ./internal/archtest/
echo "==> generated entity and app tests (no Docker)"
go test -count=1 -short ./internal/features/projects/...
if [ "${SKIP_DB:-}" != "1" ]; then
  echo "==> generated repository tests (real Postgres)"
  REQUIRE_DOCKER=1 go test -race -count=1 ./internal/features/projects/...
fi
echo "scaffold smoke passed"
