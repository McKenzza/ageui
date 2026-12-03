# Environment variables

Set the required variables in the shell that launches the backend. The LDAP values in the table are examples.

| Variable | Required | Example | Purpose |
| --- | --- | --- | --- |
| `LDAP_URI` | Yes | `ldap://ldap.example.org` | Directory endpoint. `ldap://` uses StartTLS and `ldaps://` establishes TLS immediately. |
| `LDAP_USER_DN` | Yes | `uid={username},ou=People,dc=example,dc=org` | DN template. The backend substitutes the submitted username for `{username}` and binds as that user. |
| `LDAP_CA_FILE` | No | `/path/to/ldap-ca.pem` | PEM file for the trusted LDAP certificate authority. Defaults to the system trust store. |
| `AGEUI_ORIGIN` | For access through an HTTPS proxy | `https://ageui.example.org` | External HTTPS origin without a trailing slash. The backend checks it against the `Origin` header for POST requests and marks the cookie `Secure`. Defaults to `http://127.0.0.1:8000`. |
| `SGE_ROOT` | No | `/fs/GE` | Absolute path to a Grid Engine installation accessible to the backend. Enables the startup connectivity check. |
| `SGE_CELL` | No | `default` | Grid Engine cell name. When unset, `qstat` uses the `default` cell. |

## Startup example

```sh
export LDAP_URI='ldap://ldap.example.org'
export LDAP_USER_DN='uid={username},ou=People,dc=example,dc=org'
# Set optional variables as needed:
# export LDAP_CA_FILE='/path/to/ldap-ca.pem'
# export AGEUI_ORIGIN='https://ageui.example.org'
# export SGE_ROOT='/fs/GE'
# export SGE_CELL='default'
# . "$SGE_ROOT/$SGE_CELL/common/settings.sh"
./bin/ageui-backend
```

After building with Nix, use `./result/bin/ageui-backend`.

When `SGE_ROOT` is set, the backend detects the architecture with `$SGE_ROOT/util/arch` and runs `$SGE_ROOT/bin/<arch>/qstat -xml` as its service account. The startup check has a 10-second timeout. If the check fails, the backend logs `grid_engine_check_failed` and exits. Source `settings.sh` if needed to configure the qmaster port and Grid Engine libraries. The jobs screen still shows demo data.
