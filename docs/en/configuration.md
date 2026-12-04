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
| `SGE_ROOT` | `--sge-root` | No | `/fs/GE` | Absolute path to a Grid Engine installation accessible to the backend. Enables the startup connectivity check. |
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
# Set optional variables as needed:
# export AGEUI_USETLS=true
# export AGEUI_LDAP_CA_FILE='/path/to/ldap-ca.pem'
# export AGEUI_ORIGIN='https://ageui.example.org'
# export SGE_ROOT='/fs/GE'
# export SGE_CELL='default'
# . "$SGE_ROOT/$SGE_CELL/common/settings.sh"
./bin/ageui-backend
```

After building with Nix, use `./result/bin/ageui-backend`.

Example using flags and StartTLS:

```sh
./bin/ageui-backend --ldap-uri=ldap://ldap.example.org \
  --ldap-user-dn='uid={username},ou=People,dc=example,dc=org' \
  --use-tls --ldap-ca-file=/path/to/ldap-ca.pem
```

The previous `LDAP_URI`, `LDAP_USER_DN`, and `LDAP_CA_FILE` variables now require the `AGEUI_` prefix. The corresponding flags are also available.

When `SGE_ROOT` or `--sge-root` is set, the backend detects the architecture with `$SGE_ROOT/util/arch` and runs `$SGE_ROOT/bin/<arch>/qstat -xml` as its service account. The startup check has a 10-second timeout. If the check fails, the backend logs `grid_engine_check_failed` and exits. Source `settings.sh` if needed to configure the qmaster port and Grid Engine libraries. The jobs screen still shows demo data.
