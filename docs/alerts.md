# Alerts

A webhook call or Telegram message when a pool runs low on live proxies. Alerts for a low provider balance are described under [integrations](sources-and-pools.md#integrations).

## Pool alerts

Add an alert rule to a pool to be notified when the active proxy count drops below a threshold:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  "http://localhost/api/v1/pools/{id}/alert-rules" \
  -d '{
    "enabled": true,
    "min_active_proxies": 10,
    "webhook_url": "https://example.com/rota-alerts",
    "cooldown_minutes": 30
  }'
```

Payload sent to the webhook. It is Rota's own format, so a chat service that expects its own fields, such as a Slack incoming webhook, needs something in between that translates it:
```json
{
  "event": "pool.degraded",
  "pool_id": 1,
  "pool_name": "US Residential",
  "active_proxies": 3,
  "total_proxies": 50,
  "threshold": 10,
  "fired_at": "2026-04-02T04:30:00Z"
}
```

### Telegram alerts (group topics)

Any other URL receives the generic JSON payload above. When the webhook host is
`api.telegram.org`, Rota instead calls the Telegram Bot API `sendMessage` method
and **generates the message text for you** — so you don't need a `text=`
parameter. To alert a topic inside a group:

1. Create a bot with [@BotFather](https://t.me/BotFather) and copy its token.
2. Add the bot to your group and give it permission to post in the topic.
3. Find the group's numeric `chat_id` (a negative number, e.g. `-1001234567890`)
   and the topic's `message_thread_id`.
4. Set the alert rule's **Webhook URL** to:

```
https://api.telegram.org/bot<TOKEN>/sendMessage?chat_id=<-100...>&message_thread_id=<topic_id>
```

- `message_thread_id` is optional — omit it to post to the group's main channel.
- The `bot` prefix on the token is required by Telegram; Rota adds it
  automatically if you leave it out.
- `webhook_method` is ignored for Telegram (always `POST`).

The delivered message looks like:

```
🔴 Rota pool alert
Pool: US Residential (#1)
Active proxies: 8 / 9
Threshold: 9
```
