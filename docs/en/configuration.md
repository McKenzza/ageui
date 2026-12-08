# Startup configuration

Configure the services with command-line flags or environment variables. Flags take precedence. For example, `--use-tls=false` disables TLS when `AGEUI_USETLS=true`. Run either binary with `--help` to list its flags.

### Backend

| Variable | Flag | Required | Example | Purpose |
| --- | --- | --- | --- | --- |
| `AGEUI_LDAP_URI` | `--ldap-uri` | Yes | `ldap://ldap.example.org` | Directory endpoint. `ldaps://` requires TLS to be enabled. |
| `AGEUI_LDAP_USER_DN` | `--ldap-user-dn` | Yes | `uid={username},ou=People,dc=example,dc=org` | DN template. The backend substitutes the submitted username for `{username}` and binds as that user. |
| `AGEUI_LDAP_CA_FILE` | `--ldap-ca-file` | No | `/path/to/ldap-ca.pem` | PEM file for the trusted LDAP certificate authority. Defaults to the system trust store. |
| `AGEUI_USETLS` | `--use-tls` | No | `true` | Defaults to `true`. With TLS enabled, `ldap://` uses StartTLS and `ldaps://` establishes TLS immediately. |
| `AGEUI_LOG_LEVEL` | `--log-level` | No | `INFO` | Minimum level for JSON logs. Accepts `DEBUG`, `INFO`, `WARN`, and `ERROR`. |
| `AGEUI_BACKEND_LISTEN` | `--listen` | No | `127.0.0.1:8001` | API listen address. |
| `AGEUI_ORIGIN` | `--origin` | When the browser URL differs from the default | `https://ageui.example.org` | Browser-facing HTTP or HTTPS origin without a trailing slash. The backend requires an exact match for the `Origin` header of POST requests. Session cookies use `Secure` with HTTPS. Defaults to `http://127.0.0.1:8000`. |
| `AGEUI_SESSION_TTL` | `--session-ttl` | No | `24h` | Session lifetime measured from sign-in, such as `8h` or `72h`. Minimum `1s`. The flag overrides the variable. |
| — | `--accounting-tail-bytes` | No | `33554432` | History block size for older records. Defaults to 32 MiB, range 4–512 MiB. |
| `SGE_ROOT` | `--sge-root` | Yes | `/fs/GE` | Absolute path to a Grid Engine installation accessible to the backend. Used to read jobs from Grid Engine. |
| `SGE_CELL` | `--sge-cell` | No | `default` | Grid Engine cell name. When unset, `qstat` uses the `default` cell. |

### Frontend

| Variable | Flag | Default | Purpose |
| --- | --- | --- | --- |
| `AGEUI_LOG_LEVEL` | `--log-level` | `INFO` | Minimum level for JSON logs. |
| `AGEUI_FRONTEND_LISTEN` | `--listen` | `127.0.0.1:8000` | Web UI listen address. |
| `AGEUI_BACKEND_URL` | `--backend-url` | `http://127.0.0.1:8001` | HTTP(S) API origin without a path. |

## Startup examples

LDAP connections use TLS by default. Provide a CA PEM file if the LDAP server certificate requires a custom CA. Explicitly disabling TLS for `ldap://` sends the LDAP bind password over the network unencrypted.

```sh
export AGEUI_LDAP_URI='ldap://ldap.example.org'
export AGEUI_LDAP_USER_DN='uid={username},ou=People,dc=example,dc=org'
export SGE_ROOT='/fs/GE'
# Set optional variables as needed:
# export AGEUI_LDAP_CA_FILE='/path/to/ldap-ca.pem'
# export AGEUI_ORIGIN='https://ageui.example.org'
# export AGEUI_SESSION_TTL=8h
# export SGE_CELL='default'
# . "$SGE_ROOT/$SGE_CELL/common/settings.sh"
./bin/ageui-backend
```

After building with Nix, use `./result/bin/ageui-backend`.

Example using flags and StartTLS:

```sh
./bin/ageui-backend --ldap-uri=ldap://ldap.example.org \
  --ldap-user-dn='uid={username},ou=People,dc=example,dc=org' \
  --use-tls --ldap-ca-file=/path/to/ldap-ca.pem --sge-root=/fs/GE
```

The previous `LDAP_URI`, `LDAP_USER_DN`, and `LDAP_CA_FILE` variables now require the `AGEUI_` prefix. The corresponding flags are also available.

## Direct access by HTTP

For a browser URL such as `http://192.0.2.10:8000`, set `AGEUI_ORIGIN=http://192.0.2.10:8000` on the backend. Run the frontend with `--listen=0.0.0.0:8000` or bind it to a specific local interface. The listening address and the browser origin serve different purposes.

Use HTTPS for access over untrusted networks. Direct HTTP sends login credentials and session cookies without transport encryption between the browser and the frontend. LDAP TLS is configured separately.

## Job refresh

The backend detects the architecture with `$SGE_ROOT/util/arch` and runs `qstat -xml -u '*'` using the same system account as the backend process. That account needs access to the Grid Engine job list. Source `settings.sh` if needed to configure the qmaster port and Grid Engine libraries.

The initial snapshot loads at startup. On failure or a 10-second timeout, the backend logs `grid_engine_check_failed` and exits. Each replica then refreshes one shared snapshot every 30 seconds. On transient failures, the API serves the last available result with a warning.

On desktop, the footer button refreshes active jobs or history. In History it fetches the latest records and returns to the first page with the selected page size. The settings menu contains the theme, language, and 1-, 2-, or 5-minute API polling interval. The browser remembers the setting, adds jitter, and pauses polling in hidden tabs. Manual refresh requests a new snapshot. The backend coalesces concurrent requests and runs `qstat` at least five seconds apart. The browser allows one manual click every 10 seconds.

## Queues and nodes

At startup, the backend reads cluster queue names from `cqueues` and execution hostnames from `exec_hosts` in the classic qmaster spool. It takes the spool path from `qmaster_spool_dir` in `$SGE_ROOT/$SGE_CELL/common/bootstrap` and defaults to `$SGE_ROOT/$SGE_CELL/spool/qmaster`. If queue files are unavailable, the My jobs filter uses queues found in the signed-in user's jobs. The Nodes view uses a live `qhost` snapshot and falls back to the configured names while waiting for the first successful poll.

The backend refreshes one shared `qstat -g c` snapshot per minute. Queue utilization divides the used slots by the configured total, which can include slots unavailable for new jobs. Queues without counters or with zero total slots show no percentage. The browser polls roughly once per minute while the Queues view is visible.

## Multiple replicas

Sessions, the history index, and cursor boundaries are local to each backend process. Load balancing must route requests from a session to the same backend replica. Restarting that replica requires signing in again and refreshing history.
