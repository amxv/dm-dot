---
title: "Self-hosting"
description: "Deploy your own authenticated MCP and REST API with Vercel and Upstash Redis."
order: 2
category: Start
---

This guide covers running **your own dm-dot API**. Deploy the Go MCP and REST endpoints as Vercel Functions, backed by Upstash Redis to persist your dot's webhook subscription. You'll get two authenticated routes, `/mcp` and `/v1/messages`, on **your own Vercel hostname or custom domain**.

## Prerequisites

- A Vercel account with access to the source repository.
- An Upstash Redis database with its HTTPS REST endpoint and REST token. Prefer a **dedicated** database because it stores a webhook signing secret.
- A long, random API key stored in your password manager or secret store.
- Go 1.26+ for local development and testing; the Vercel Go builder installs its own toolchain.

The baseline architecture does not require Docker, a VPS, an OAuth identity provider, or an OpenAI Platform API key.

## 1. Provision Redis

Create an Upstash Redis database through the [Upstash console](https://console.upstash.com/) (or its official API). For a small personal deployment, select a supported free tier if available. Prefer **TLS enabled**, **eviction disabled**, and a region near your Vercel function.

Find the database's REST URL and token. **Do not put the REST token in a tracked `.env` file or documentation.** Pricing, limits, and free-tier availability are determined by Upstash, not this repository.

`dm-dot` uses the Upstash REST API and does not need a Redis TCP connection string. The application owns one key:

```text
dm-dot:subscription:v1
```

This key holds the subscription callback URL, HMAC signing secret, ID, and expiration. Its Redis TTL follows the granted subscription duration. **It does not store message bodies.**

## 2. Create your Vercel project

Import the GitHub repository in Vercel, or use the CLI from the repository root:

```bash
vercel project create my-dm-dot-api
vercel link --yes --project my-dm-dot-api
```

Configure:

| Setting | Value |
| --- | --- |
| Root directory | `.` (repository root) |
| Framework preset | **Other** |
| Source branch | `main` |
| Function entry point | `api/mcp.go` |
| Public MCP route | `/mcp` (rewritten to `/api/mcp`) |
| Max function duration | 60 seconds (configured in `vercel.json`) |

When linking a private repository, grant the Vercel GitHub integration access to **this repository**, not unnecessarily to every private repository.

The repository-root `vercel.json` disables automatic Git deployments, so deploy manually with the Vercel CLI or configure your own CI. If you want automated deployments, the example [API GitHub Actions workflow](https://github.com/amxv/dm-dot/blob/main/.github/workflows/api-deploy.yml) requires **your own** Vercel project ID, organization ID, and project-scoped token. None of the maintainer's credentials or deployment settings are needed to self-host the API.

## 3. Set Production secrets

| Variable | Required | Description |
| --- | --- | --- |
| `KEYMASTER_ISSUER` | Yes | Your keymaster authorization server origin |
| `MCP_RESOURCE_URL` | Yes | This deployment's exact MCP URL, for example `https://YOUR-API-HOST/mcp`. Nothing is registered in keymaster: approving the first connection adds the server |
| `KEYMASTER_OWNER_SUBJECT` | Yes | The owner subject configured in keymaster |
| `DM_DOT_REST_API_KEY` | Yes, for REST | Separate bearer token authorizing `POST /v1/messages` |
| `UPSTASH_REDIS_REST_URL` | Yes | HTTPS endpoint for the dedicated Redis REST API |
| `UPSTASH_REDIS_REST_TOKEN` | Yes | REST token to read/write the subscription key |

The three keymaster variables are not secrets. Configure the REST key and Redis values as **sensitive Production secrets** in Vercel. For example, the Vercel CLI prompts for each value:

```bash
vercel env add KEYMASTER_ISSUER --environment production
vercel env add MCP_RESOURCE_URL --environment production
vercel env add KEYMASTER_OWNER_SUBJECT --environment production
vercel env add DM_DOT_REST_API_KEY --environment production --sensitive
vercel env add UPSTASH_REDIS_REST_URL --environment production --sensitive
vercel env add UPSTASH_REDIS_REST_TOKEN --environment production --sensitive
```

The CLI also supports piping values through standard input for automation. Avoid passing tokens in command-line arguments, where they may end up in shell history or process listings.

MCP clients sign in through keymaster; see [keymaster's setup guide](https://keymaster.ashray.xyz/docs/setup). Nothing is registered there: the first connection asks you to approve this new server.

## 4. Deploy and verify

```bash
go test ./...
go vet ./...
vercel deploy --prod --yes
```

The public route follows this pattern:

```text
https://YOUR-API-HOST/mcp
```

Expected outcomes:

1. Without a bearer token, the MCP endpoint responds with **HTTP 401** and a `WWW-Authenticate` challenge pointing at `/.well-known/oauth-protected-resource/mcp`, which names your keymaster.
2. If a keymaster variable is missing or invalid, it responds with **HTTP 503** and refuses requests.
3. After an MCP client signs in through keymaster, MCP `initialize` and `server/discover` advertise `events`, `tools/list` exposes `send_to_dot`, and `events/list` exposes `message.created`.
4. Before a dot subscribes, calling `send_to_dot` returns a **tool error** saying there is no active subscription. That is expected; it also confirms the application can query Redis.
5. `POST /v1/messages` requires `Authorization: Bearer <DM_DOT_REST_API_KEY>`; with no subscription it returns `409`, and after delivery succeeds it returns `202`.

Use [Getting started](/docs/getting-started) to connect ChatGPT and subscribe the dot. Follow [Troubleshooting](/docs/troubleshooting) if the platform's event source list lags behind the plugin UI.

## Updating or recovering

- **Changing secrets:** Update the Vercel Production secret(s) and **redeploy**. Redeploying is required for the running function to receive new values.
- **Revoking a client:** Revoke its connection on keymaster's connected clients page. Its refresh token stops at once and its last access token expires within an hour.
- **Changing the keymaster issuer or owner:** The subscription ID incorporates both, so reconnect and re-subscribe the dot afterwards.
- **Replacing Redis:** Recreate the variables and have the dot subscribe again. Existing subscriptions are not automatically migrated.
- **Refreshing a subscription:** The client calls `events/subscribe` again before `refreshBefore`. No background cron refresh is provided by `dm-dot`.
- **Separating environments:** Use independent Redis databases and separate keymaster resource URLs for production and staging. Never point both environments at the same single-subscription key.

### Deployment protection

Vercel project-wide authentication, an upstream access gateway, or private network protection can prevent ChatGPT from reaching `/mcp`. The application-level OAuth check **does not bypass** those layers. Verify that external MCP clients can reach the endpoint, its metadata, and keymaster. Do not disable account or workspace security controls without evaluating the consequences.

Next: [Security](/docs/security) · [Troubleshooting](/docs/troubleshooting).
