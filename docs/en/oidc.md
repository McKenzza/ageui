# OpenID Connect sign-in

[Documentation](README.md) · [На русском](../ru/oidc.md)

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
export AGEUI_OIDC_SCOPES="openid profile email"
export AGEUI_OIDC_PROVIDER_NAME=Keycloak
# export AGEUI_OIDC_CA_FILE=/etc/ageui/corporate-ca.pem
# export AGEUI_OIDC_REFRESH=true
# export AGEUI_OIDC_LOGOUT_MODE=optional
# export AGEUI_OIDC_AUTO_REDIRECT=true  # oidc mode only
```

Equivalent flags are `--auth-mode`, `--access-url`, `--oidc-issuer`, `--oidc-client-id`, `--oidc-client-secret-file`, `--oidc-username-claim`, `--oidc-scopes`, `--oidc-provider-name`, `--oidc-ca-file` and `--oidc-auto-redirect`. Defaults are preferred_username, openid profile email, SSO, system CA roots and manual sign-in. The optional PEM file extends system roots. Restart after rotating the secret.

## Verification and operations

Check `GET /api/auth/config`, sign in from a private browser window, then compare your username, jobs, history and favorites with your LDAP session. Switch all replicas to oidc. To roll back, restore LDAP configuration and use ldap mode. A mode change does not automatically revoke sessions.

Forward callback parameters but omit query strings and cookies from proxy logs. Allow outbound HTTPS to discovery, JWKS and token endpoints. Discovery runs on demand and retries after a 15-second failure cooldown. HA replicas must share the same configuration and cluster ID. Allow creation of ageui_ha_oidc and its index at startup. HA supports cross-replica callbacks. Otherwise use the same backend throughout login. Sign-in attempts expire after five minutes and a new attempt replaces the previous browser cookie.

AgeUI issues a Secure HttpOnly browser session cookie with a server-side AGEUI_SESSION_TTL limit. Disabling an identity at the provider does not revoke existing AgeUI sessions. Choose TTL accordingly. Automatic redirects pause after logout and errors.

Look for oidc_login and its result field in the logs. Monitor ageui_oidc_login_total by result and ageui_oidc_callback_duration_seconds for callback processing and failed starts.

## Session renewal with refresh tokens

`AGEUI_OIDC_REFRESH=true` is the default (flag `--oidc-refresh=true`). Enable refresh token issuance for the client at your provider. AgeUI does not add `offline_access` automatically. If no refresh token is issued or renewal is disabled, the existing `AGEUI_SESSION_TTL` policy applies. LDAP is unchanged.

The first protected API request after the earlier of access token and ID token expiry triggers [renewal](https://openid.net/specs/openid-connect-core-1_0.html#RefreshTokens). An open tab may trigger renewal by polling. AgeUI replaces the refresh token when the provider rotates it. If the response includes neither an access token lifetime nor an ID token, the next check is due in five minutes. `AGEUI_SESSION_TTL` remains the absolute lifetime measured from sign-in.

An `invalid_grant` response or an identity mismatch ends the session. A transient provider failure returns `503` with `Retry-After: 10` on protected requests. Sign-out remains available. Look for `oidc_refresh` with result `success`, `rejected` or `unavailable` in the logs.

The backend stores encrypted refresh data in memory or, in HA, in the PostgreSQL table `ageui_ha_session`. Upgrades require permission to add `refresh_at` and `refresh_data`. Use the same OIDC settings and client secret on all replicas. Changing the secret or disabling renewal requires a new sign-in when an existing token next needs rotation. Sign in again to enable renewal for sessions created before the upgrade.

## SSO logout

Register the exact post-logout redirect URI `https://ageui.example.org/login?logout=1` with the provider using your public AgeUI origin. The `logout=1` parameter prevents automatic sign-in.

Set `AGEUI_OIDC_LOGOUT_MODE` or `--oidc-logout-mode` on all replicas.

- `optional` (default) shows an initially unchecked “Forget me” checkbox.
- `local` ends only the AgeUI session.
- `always` requests provider logout for every OIDC session sign-out.

AgeUI ends the local session first. For [RP-Initiated Logout](https://openid.net/specs/openid-connect-rpinitiated-1_0.html), the browser opens the HTTPS `end_session_endpoint` from Discovery with `client_id` and `post_logout_redirect_uri`. AgeUI does not retain ID tokens for `id_token_hint`. The provider may require confirmation or lack support for this flow. Without an endpoint only local logout is available. If navigation fails, the provider session may remain active.

LDAP sign-out is local and skips the dialog. Settings show the sign-in method for sessions created after the upgrade. Saved filter sets, favorites and preferences are preserved.

## Provider-initiated logout

In `oidc` and `both` modes AgeUI supports [Back-Channel Logout](https://openid.net/specs/openid-connect-backchannel-1_0.html) independently of `AGEUI_OIDC_LOGOUT_MODE`.

1. Register `https://ageui.example.org/api/auth/oidc/backchannel-logout` as the client's backchannel logout URL using your AgeUI domain. Allow the provider to POST to this URL without browser authentication. Exclude request bodies from logs.
2. For session-specific logout, include the same `sid` in the ID token and Logout Token. If both `sid` and `sub` are present, both must match. A lone `sub` revokes all OIDC sessions for that subject, issuer and client in the cluster. LDAP sessions remain active.
3. Sign in again after upgrading. End the session at the provider and check the `oidc_backchannel_logout` log entry. The next protected request with the old cookie should return `401`. Open pages detect logout when refreshing data.

AgeUI verifies the signature, issuer, audience, `iat`, `exp`, `jti`, logout event and absence of `nonce`. Signed JWTs must be at most five minutes old with up to one minute of forward clock skew. Duplicate deliveries cannot revoke new sessions. HA upgrades require permission to alter `ageui_ha_session` and create indexes. This table stores hashed identifiers. Older sessions without identifiers remain valid until logout or expiry.
