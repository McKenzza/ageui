# Startup configuration

Configure the services with command-line flags or environment variables. Flags take precedence. For example, `--use-tls=false` disables TLS when `AGEUI_USETLS=true`. Run either binary with `--help` to list its flags.

### Backend

| Variable | Flag | Required | Example | Purpose |
| --- | --- | --- | --- | --- |
| `AGEUI_LDAP_URI` | `--ldap-uri` | Yes | `ldap://ldap.example.org` | Directory endpoint. `ldaps://` requires TLS to be enabled. |
| `AGEUI_LDAP_USER_DN` | `--ldap-user-dn` | Yes | `uid={username},ou=People,dc=example,dc=org` | DN template. The backend substitutes the submitted username for `{username}` and binds as that user. |
| `AGEUI_LDAP_CA_FILE` | `--ldap-ca-file` | No | `/path/to/ldap-ca.pem` | PEM file for the trusted LDAP certificate authority. Defaults to the system trust store. |
| `AGEUI_USETLS` | `--use-tls` | No | `true` | Defaults to `false`. When enabled, `ldap://` uses StartTLS and `ldaps://` establishes TLS immediately. |
| `AGEUI_BACKEND_LISTEN` | `--listen` | No | `127.0.0.1:8001` | API listen address. |
| `AGEUI_ORIGIN` | `--origin` | For access through an HTTPS proxy | `https://ageui.example.org` | External HTTPS origin without a trailing slash. The backend checks it against the `Origin` header for POST requests and marks the cookie `Secure`. Defaults to `http://127.0.0.1:8000`. |
| `SGE_ROOT` | `--sge-root` | Yes | `/fs/GE` | Absolute path to a Grid Engine installation accessible to the backend. Used to read jobs from Grid Engine. |
| `SGE_CELL` | `--sge-cell` | No | `default` | Grid Engine cell name. When unset, `qstat` uses the `default` cell. |

### Frontend

| Variable | Flag | Default | Purpose |
| --- | --- | --- | --- |
| `AGEUI_FRONTEND_LISTEN` | `--listen` | `127.0.0.1:8000` | Web UI listen address. |
| `AGEUI_BACKEND_URL` | `--backend-url` | `http://127.0.0.1:8001` | HTTP(S) API origin without a path. |

## Startup examples

Without TLS, LDAP simple bind sends the password over the network unencrypted. For an encrypted connection, enable `--use-tls` and provide a CA PEM file if needed.

```sh
export AGEUI_LDAP_URI='ldap://ldap.example.org'
export AGEUI_LDAP_USER_DN='uid={username},ou=People,dc=example,dc=org'
export SGE_ROOT='/fs/GE'
# Set optional variables as needed:
# export AGEUI_USETLS=true
# export AGEUI_LDAP_CA_FILE='/path/to/ldap-ca.pem'
# export AGEUI_ORIGIN='https://ageui.example.org'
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

## Job refresh

The backend detects the architecture with `$SGE_ROOT/util/arch` and runs `qstat -xml -u '*'` from the Grid Engine installation as its service account. That account needs access to the cluster job list. Source `settings.sh` if needed to configure the qmaster port and Grid Engine libraries.

The initial snapshot loads at startup. If it fails or exceeds the 10-second timeout, the backend logs `grid_engine_check_failed` and exits. Each replica then refreshes one shared snapshot every 30 seconds. When a refresh fails, it serves the last available snapshot with a warning.

Use the footer to refresh manually or select a 1-, 2-, or 5-minute auto-refresh interval. The browser remembers the setting and adds up to 15 seconds of jitter in either direction. Hidden tabs pause polling. Manual refresh requests a new snapshot. The backend coalesces concurrent requests and runs `qstat` at least five seconds apart. The browser allows one manual click every 10 seconds. At the default interval with 1,000 active tabs, the expected average API load is about 17 requests per second, while the `qstat` frequency stays the same.
