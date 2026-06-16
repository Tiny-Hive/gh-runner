# deploy-approver

Telegram inline-keyboard CD approval for K8s deployments.

## Flow

1. CI build succeeds → POST `/webhook` with payload
2. Service sends Telegram message with `[✅ Deploy] [❌ Skip]` buttons
3. User taps Deploy → service runs `kubectl rollout restart`
4. Message updates with result

## Env

| Var | Required | Description |
|-----|----------|-------------|
| `TG_BOT_TOKEN` | ✅ | Telegram Bot API token (dedicated bot, not shared) |
| `NOTIFY_CHAT_ID` | ✅ | Default chat ID for notifications |
| `APPROVED_USER_IDS` | | Comma-separated user IDs allowed to approve in groups. Empty = anyone |
| `TIMEOUT_MINUTES` | | Auto-skip timeout (default: 30) |
| `LISTEN_ADDR` | | HTTP listen address (default: `:8090`) |

## Webhook payload

```json
{
  "sha": "abc1234...",
  "namespace": "tiny-hive-prod",
  "deploy": "control-plane-api,control-plane-web",
  "branch": "staging",
  "message": "feat: new feature",
  "repo": "Tiny-Hive/control-plane",
  "chat_id": 908624017
}
```

`namespace`, `deploy`, `sha` are required. `chat_id` overrides `NOTIFY_CHAT_ID`.

## CI integration

Add to your GitHub Actions workflow after the build step:

```yaml
- name: Request deploy approval
  if: success()
  run: |
    curl -sf -X POST http://deploy-approver.ci-cd.svc:8090/webhook \
      -H 'Content-Type: application/json' \
      -d '{
        "sha": "${{ github.sha }}",
        "namespace": "tiny-hive-prod",
        "deploy": "control-plane-api,control-plane-web",
        "branch": "${{ github.ref_name }}",
        "message": "${{ github.event.head_commit.message }}",
        "repo": "${{ github.repository }}"
      }'
```
