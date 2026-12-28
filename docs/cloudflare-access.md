# Signing in with Cloudflare Access

You can configure ave to work with [Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/policies/access/) for logging in.

This enables you to sign in users based on the email the used to sign into Cloudflare Access, skipping the ave log-in
screen entirely.

Cloudflare adds a
signed token to every request it lets through (the `Cf-Access-Jwt-Assertion` header); ave verifies it and uses its
email.

```mermaid
flowchart LR
    user[Browser] -->|HTTPS| cf[Cloudflare Access]
    cf <-->|sign in| idp[Your identity provider]
    cf -->|request + Cf-Access-Jwt-Assertion| ave[ave]
    lan[Browser on your LAN] -->|no token: name and password| ave
```

## Setup

1. In Cloudflare Zero Trust, add a **self-hosted application** for ave's hostname, with a policy for who may use it.
2. Copy the application's **Application Audience (AUD) tag**, from its settings, and your **team domain**, from Zero
   Trust's settings (e.g. `myteam.cloudflareaccess.com`).
3. Configure ave:

   ```yaml
   auth:
     cloudflare_access:
       enabled: true
       team_domain: myteam.cloudflareaccess.com
       audience: <AUD tag>
   ```

   or `AVE_AUTH_CLOUDFLARE_ACCESS_ENABLED=true`, `AVE_AUTH_CLOUDFLARE_ACCESS_TEAM_DOMAIN` and
   `AVE_AUTH_CLOUDFLARE_ACCESS_AUDIENCE`. ave refuses to start if it is enabled without both.

## Linking accounts

Each ave user can be linked to one Cloudflare email, shown in the account menu. The first time an email arrives:

- **Already signed in** to ave in that browser: the email is linked to that user.
- **Existing account**: sign in once with your ave name and password, and the email is linked.
- **New account**: while sign-ups are open (the first user, or `auth.allow_signup: true`), "Create an account" shows
  the email and asks only for a name. A password is optional, and only needed to sign in without Cloudflare.

Emails only ever come from verified Cloudflare tokens, they are never user-inputted (so a user cannot claim any email,
only
the one they signed into Cloudflare with). Once a user is associated to an email, that email cannot be associated to a
new user.

## Good to know

- Requests that don't come through Cloudflare, e.g. on your LAN, have no token and use name and password as usual.
- A request with an invalid token is refused, even if the browser has an ave session.
- Signing out also signs you out of Cloudflare (`/cdn-cgi/access/logout`); otherwise Cloudflare would sign you
  straight back in.
- Cloudflare decides who gets in. To let everyone your Access policy allows create an account, set
  `auth.allow_signup: true`.
