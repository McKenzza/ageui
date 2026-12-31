# Grid Engine deployment tests

[Documentation](README.md) · [На русском](../ru/deployment-tests.md)

Run from the repository root on a disposable Linux host with local Docker, Compose v2, Bash, GNU Make, Go as specified in the [Makefile](../../Makefile), Git, OpenSSL, Python 3.10+ and cryptography 40+. Docker must be able to bind-mount the checkout. The first run downloads build dependencies. Use a clean test machine with no production credentials. The tests generate temporary certificates, passwords and synthetic LDAP records. The test browser runs without its Chromium sandbox inside an isolated container.

| Command | What it verifies |
| --- | --- |
| `make test-integration` | Synthetic local and remote HTTP scenarios |
| `make test-gridengine` | Real Grid Engine jobs on two workers and parity between local clients and the agent |
| `make test-deployment` | Separate application containers, real queue, Chromium and PostgreSQL |
| `make test-kind` | Kubernetes applications, external agents, failover, upgrade and rollback |

## Compose

The [runner](../../tests/deployment/test.sh) layers an [overlay](../../tests/deployment/compose.yml) on [tests/docker-compose.yml](../../tests/docker-compose.yml). Only the two trusted agents join both internal networks. They read the shared cell directory through a read-only mount. Each uses a separate identity and the [coordinated collector](agent.md#coordinated-collection) role has access to the lease table. The backend runs from a scratch image with no Grid Engine installation or spool. The test checks both agent ports, verifies that the qmaster port is open from the agent and rejects backend access by name and IP.

The runner submits a held job as tester using qsub on qmaster. [Chromium](../../tests/deployment/browser.py) signs in, opens the job and checks the held count on the user card. The runner releases the job and waits up to 150 seconds for a successful record matching the cluster, owner, number and name in PostgreSQL. A new browser session opens that job from history. No browser fixture intercepts the requests.

## Kubernetes

Install kind 0.30.0, kubectl 1.34.0 and curl. Fetch the full Git history for the upgrade baseline. The [kind script](../../tests/deployment/kind.sh) creates a temporary cluster using kindest/node:v1.34.0. Only its node joins the API bridge. The agents, LDAP directory, database and Grid Engine remain external Docker containers. The test verifies network reachability from the backend Pod. Docker bridge isolation supplies the network boundary in this lab.

The [manifests](../../tests/deployment/manifests.py) start one Pod per service. The test scales both to two, replaces a backend Pod, signs in through a loopback port-forward and stops the selected agent. It renews both leaf certificates under the existing CA, rotates the backend Secret and restarts the agents in turn. It verifies selection through the authenticated administration API.

The default starting revision is the A11 commit `48c6df6`. Use `AGEUI_UPGRADE_FROM=<commit> make test-kind` for another trusted revision compatible with coordinated collection and the current schema. The test rolls out the working tree to the backend and then frontend. It runs `kubectl rollout undo` in reverse order, checks the restored binary versions and reuses the same session. Database and CA rollback are outside this scenario. For a real upgrade retain compatible images, keys and a verified database backup.

## CI and cleanup

[Deployment checks](../../.github/workflows/deployment.yml) run fast checks on pull requests and main pushes. The weekly and manual runs also exercise PostgreSQL HA, synthetic browser tests, the real two-worker cluster and both deployments. [Security checks](../../.github/workflows/security.yml) run independently.

The runner deletes its kind cluster, Compose project, named volume, temporary images and private directory on exit. Docker build caches, the shared Grid Engine test image and the kind node image may remain. After a host crash, identify the exact project from the run log. Delete only the matching kind cluster, Compose resources and `bin/lab.*` directory. Never publish that directory or the resolved Compose configuration.
