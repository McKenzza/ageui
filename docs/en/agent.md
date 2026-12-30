# Grid Engine agent

Use the optional agent when the backend runs outside the set of trusted Grid Engine hosts, for example in Kubernetes. One agent serves one cluster and cell. The frontend and browser only communicate with the existing AgeUI API. No Kubernetes resources are required to run the agent.

## Prepare the trusted host

Build with `make agent` and copy `bin/ageui-agent` to an existing Grid Engine client host. Run it as a dedicated unprivileged OS user with the required submit host permissions, Grid Engine environment and read access to accounting. Administrative commands also require the corresponding host and user privileges. Keep the installation, client binaries and agent configuration outside the service user's write access. The agent runs the clients under its own OS identity.

Use separate certificates for the agent and backend. Issue a server certificate for the DNS name in the agent URL and a client certificate with client authentication usage and the exact DNS SAN in `--client-name`. Use a dedicated client CA, restrict private key permissions and allow inbound connections only from backends. Restart the processes after replacing certificates. Both peers require TLS 1.3.

## Issue and renew certificates

The [script](../../scripts/agent-certs.py) requires Python 3 and `cryptography` 40 or later. Use it for a dedicated AgeUI CA. Run the commands from the repository root and keep the output in a private location outside the repository.

```sh
scripts/agent-certs.py init "$HOME/ageui-certs" --host agent.example.org --client-name backend.example.org
scripts/agent-certs.py check "$HOME/ageui-certs"
scripts/agent-certs.py renew "$HOME/ageui-certs" "$HOME/ageui-next" --days 90
```

Without `--host`, the agent SANs are `localhost` and `127.0.0.1`. Repeat `--host` for several addresses. The default `--client-name` is `ageui-backend`. Leaf validity defaults to 90 days (`--days`), new CA validity to 365 days (`--ca-days`).

The `renew` command preserves SANs and unencrypted RSA keys of at least 2048 bits, verifies signatures and writes to a new directory. Add `--renew-ca` to renew the CA or repair duplicate Basic Constraints. In that case update the trusted CA on both sides. No CSRs are required.

Keep the full set and `ca.key` on a protected issuance machine. Give the agent only `ca.crt`, `agent.crt`, `agent.key` and the backend only `ca.crt`, `backend.crt`, `backend.key`. Adjust the paths below accordingly. Both agent `--ca` and backend `AGEUI_AGENT_CA` use copies of the same `ca.crt`. Restart both processes after deployment.

## Start the agent

```sh
bin/ageui-agent --listen 10.0.0.5:9443 \
  --sge-root /opt/gridengine --sge-cell default --cluster-id research \
  --ca /etc/ageui/backend-ca.pem --client-name backend.example.org \
  --cert /etc/ageui/agent.pem --key /etc/ageui/agent.key
```

The example assumes that `agent.example.org` resolves to the agent address. The default listener is `127.0.0.1:9443`. The installation and cell default to `SGE_ROOT` and `SGE_CELL`, with `default` as the cell fallback. The cluster ID defaults to the cell.

## Configure the backend

Keep existing authentication, database and public URL settings. Add the following settings on every API replica.

```sh
export AGEUI_GRIDENGINE_MODE=remote
export AGEUI_AGENT_URL=https://agent.example.org:9443
export AGEUI_AGENT_CA=/etc/ageui/agent-ca.pem
export AGEUI_AGENT_CERT=/etc/ageui/backend.pem
export AGEUI_AGENT_KEY=/etc/ageui/backend.key
export AGEUI_METRICS_CLUSTER_ID=research
export SGE_CELL=default
bin/ageui-backend
```

The backend needs no Grid Engine binaries or shared filesystem. It contacts the agent at startup and checks cluster and cell on every request. It uses the installation path reported by the agent for history and notification checkpoints. If you also set `SGE_ROOT` on the backend, it must match. Preserve the existing source path and cluster ID when migrating. In HA, use the same agent endpoint on all replicas. There is no automatic failover between agents. If the agent is unavailable, the backend never runs commands locally. To return to local mode, restore local access, unset the four agent connection settings, set `AGEUI_GRIDENGINE_MODE=local` and restart.

## Permissions and limits

By default the agent reads jobs, nodes, queues, roles, spool metadata and accounting. All clients with the configured identity can read cluster-wide data. Protect the backend certificate as a service credential. The backend enforces session permissions, ownership, confirmations and user audit. The agent authenticates the backend, validates operation parameters and enforces service-wide grants. It does not authenticate individual browser users.

To permit changes, add only the required categories to the agent's `--allow-writes` flag and restart. For example, `--allow-writes=jobs,queues` permits both groups. AgeUI permissions and Grid Engine permissions still apply.

- `jobs` covers personal and administrative job actions, including deletion and priority changes.
- `queues` covers queue state, slots, membership, access lists and thresholds.
- `roles` covers changes to Grid Engine operators and managers.

The private protocol accepts named operations. It does not accept a shell command or caller-selected file path. The agent admits eight concurrent requests. Commands have a 10-second deadline and a 32 MiB output limit. Accounting reads transfer up to 1 MiB per range and reject a changed file generation. Check the actual cluster state after a failed write before trying again.

Run `make test-integration` for the frontend, backend and agent with synthetic data. Run `make test-gridengine` for real jobs and accounting on the disposable two-node Docker cluster.
