# Chat

Mention the bot, or reply to one of its messages, and it answers through OpenRouter.

- Mention: `@Caffeinator what do you think about this?`
- Reply: reply directly to a bot message, with or without an `@`.

Chat needs `OPENROUTER_API_KEY`. The bot refuses to start without it.

## Context

- A plain mention includes the last `CHAT_CONTEXT_MESSAGES` messages, 10 by default.
- A reply uses the replied-to message plus up to 9 messages before it.
- If the replied-to message is gone or inaccessible, it falls back to the last 10 messages.
- Bot messages are sent as `assistant` turns. Everything else is a `user` turn with the author name prefixed.
- Context messages include UTC RFC3339 timestamps.
- The prompt marks earlier messages as reference only. The final user message is the request, and older context may be unrelated.
- The default system prompt tells the bot to reply like a peer, keep sentences simple, avoid em dashes, accept a human name like "Sam", refuse titles like "my lord" with a dry joke, and stay under 280 characters unless asked for more. Override it with `CHAT_SYSTEM_PROMPT`.
- The bot sees a person's server nickname when Discord includes it, then their global display name. Messages fetched from the API only carry the global name.

## Web search

- The model searches the web when it decides it needs current information.
- Searches are capped by `OPENROUTER_WEB_SEARCH_MAX_USES`, 2 by default.
- Results per search are capped by `OPENROUTER_WEB_SEARCH_MAX_RESULTS`, 3 by default.
- Citations come back as inline Discord markdown links.
- The prompt asks for at most two citations unless the user asks for more, and forbids inventing URLs.
- Web search uses OpenRouter credits. The default Exa engine costs roughly $0.007 per search, plus model token costs.
- Disable it with `OPENROUTER_WEB_SEARCH=false`.

## Discord formatting

- Users are mentioned with `<@1234567890>`.
- Channels are mentioned with `<#1234567890>`.
- Timestamps use Unix seconds, for example `<t:1795222140:R>` or `<t:1795222140:f>`.
- The bot includes the current Unix time in each request so timestamps stay accurate.
- User mentions can ping. `@everyone`, `@here`, and role mentions are blocked.

## Images

- Attach an image to a mention or reply and the bot can see it.
- Images on the replied-to message are also included.
- Supported types: PNG, JPEG, WebP, and GIF.
- Default limits: `VISION_MAX_IMAGES` of 4 per request and `VISION_MAX_IMAGE_MB` of 8 MB per image.
- Only the current and replied-to message images are sent, not the whole channel history.
- Disable it with `VISION_ENABLED=false`.

## Routing

Before replying, a small router classifies the final message as `chat` or `management`.

- `chat`: the normal prompt, memory, and recent channel context. No management tools, permission block, or server structure list.
- `management`: the management prompt, permission context, resource lists, and plan flow.

The router runs when `MANAGEMENT_ENABLED=true`. It uses `OPENROUTER_MODEL` with a 5 second timeout and JSON output. A reply to a pending plan bypasses the router. If the router fails or returns an unknown route, the message uses the chat path.

Normal chat does not receive the full channel or role list. If you ask about server structure without requesting a change, the bot may not have that list. Phrase the request as a change to see resolved targets.

## Server management

When `MANAGEMENT_ENABLED=true` and the user has the required permissions, the model can propose channel and role changes. Chat never applies a change directly. It posts a plan with `Proceed` and `Cancel` buttons, and only the user who asked can confirm it. See [server management](management.md).

## Limits

- Other bots and the bot's own messages are ignored.
- Direct messages are ignored. Server channels only for now.
- Replies and mentions are rate limited per user with `CHAT_RATE_LIMIT_CAPACITY` and `CHAT_RATE_LIMIT_SECONDS`.
- Concurrent model requests are capped by `CHAT_MAX_CONCURRENT`.
- Responses are split across at most `CHAT_MAX_CHUNKS` messages, 3 by default.

Messages in the context window are sent to OpenRouter. Do not mention the bot in channels where that is not acceptable.

## `/ask`

`/ask` uses the same pipeline as a mention, with two extra controls.

- `history_length` defaults to 10. It can be raised to 100.
- `disable_memory` skips both memory reads and memory writes for that ask.
- Responses are public.

```text
/ask text:what did we decide about the deploy? history_length:30
```
