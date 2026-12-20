# OpenID Connect sign-in

AgeUI supports one issuer per deployment. Start with `AGEUI_AUTH_MODE=both` and your existing LDAP configuration. Use `oidc` to enforce provider MFA because direct LDAP sign-in bypasses it. In this mode LDAP configuration is optional and `POST /api/login` returns 403. The default is `ldap`.

## Provider setup

1. Create a confidential client using the authorization code flow with PKCE S256 and query response mode. Register the exact redirect URI `https://ageui.example.org/api/auth/oidc/callback` with your public HTTPS hostname.
2. Restrict access to cluster users. Map a unique username that users cannot edit into the ID token. It must match the LDAP uid and Grid Engine owner exactly. This value controls access to jobs and profiles. AgeUI does not recheck LDAP, fold case or strip domains. Names must match `^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,254}$`.
3. With [Keycloak](https://www.keycloak.org/securing-apps/oidc-layers), use your existing OpenLDAP federation realm. Enable Client authentication and Standard flow. If preferred_username differs from uid, map LDAP uid to a read-only attribute, then use a client mapper to include it as a string called sge_uid in the ID token. Set `AGEUI_OIDC_USERNAME_CLAIM=sge_uid`.
4. With [authentik](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/), configure your LDAP source and an application with an OAuth2/OpenID provider. Select a signing key and verify the username scope mapping. Use the exact issuer from discovery, including any trailing slash, for example `https://auth.example.org/application/o/ageui/`.

## Configuration

Set AGEUI_ACCESS_URL on both services. The remaining options belong to the backend. Retain the existing Grid Engine and database settings. Restrict the secret file to the backend service account.

```sh
export AGEUI_ACCESS_URL=https://ageui.example.org
export AGEUI_AUTH_MODE=both
export AGEUI_OIDC_ISSUER=https://keycloak.example.org/realms/corp
export AGEUI_OIDC_CLIENT_ID=ageui
export AGEUI_OIDC_CLIENT_SECRET_FILE=/etc/ageui/oidc.secret
export AGEUI_OIDC_USERNAME_CLAIM=preferred_username
export AGEUI_OIDC_SCOPES="openid profile"
export AGEUI_OIDC_PROVIDER_NAME=Keycloak
# export AGEUI_OIDC_CA_FILE=/etc/ageui/corporate-ca.pem
# export AGEUI_OIDC_AUTO_REDIRECT=true  # oidc mode only
```

Equivalent flags are `--auth-mode`, `--access-url`, `--oidc-issuer`, `--oidc-client-id`, `--oidc-client-secret-file`, `--oidc-username-claim`, `--oidc-scopes`, `--oidc-provider-name`, `--oidc-ca-file` and `--oidc-auto-redirect`. Defaults are preferred_username, openid profile, SSO, system CA roots and manual sign-in. The optional PEM file extends system roots. Restart after rotating the secret.

## Verification and operations

Check `GET /api/auth/config`, sign in from a private browser window, then compare your username, jobs, history and favorites with your LDAP session. Switch all replicas to oidc. To roll back, restore LDAP configuration and use ldap mode. A mode change does not automatically revoke sessions.

Forward callback parameters but omit query strings and cookies from proxy logs. Allow outbound HTTPS to discovery, JWKS and token endpoints. Discovery runs on demand and retries after a 15-second failure cooldown. HA replicas must share the same configuration and cluster ID. Allow creation of ageui_ha_oidc and its index at startup. HA supports cross-replica callbacks. Otherwise use the same backend throughout login. Sign-in attempts expire after five minutes and a new attempt replaces the previous browser cookie.

AgeUI issues a Secure HttpOnly browser session cookie with a server-side AGEUI_SESSION_TTL limit. Logout is local. Disabling an identity at the provider does not revoke existing AgeUI sessions. Choose TTL accordingly. Automatic redirects pause after logout and errors.

Look for oidc_login and its result field in the logs. Monitor ageui_oidc_login_total by result and ageui_oidc_callback_duration_seconds for callback processing and failed starts.
