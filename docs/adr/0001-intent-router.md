# 1. Intent router for management context

Date: 2026-11-29

## Status

Accepted

## Context

Server management adds tool schemas, a permission block, and channel and role lists to the model request. Sending that on every mention makes normal chat pay for context it does not use. The context also grows as a server adds channels and roles.

The bot already has a single chat path. Management is off by default. When it is on, every invoked message from a capable user receives the management context.

## Decision

Add a small router in `agent/`. On every invoked message when management is enabled, the router classifies the final cleaned message as `chat` or `management`.

- Only the management route builds the permission context, resource lists, and tools.
- The chat route keeps the normal prompt, memory, memes, and recent channel context.
- Plan revisions bypass the router.
- The router uses the same `OPENROUTER_MODEL`, a 5 second timeout, JSON output, temperature 0, and 256 max tokens.
- It sees the final message only. It does not see memory, tools, or server structure.
- Any router failure, invalid JSON, or unknown route falls back to chat.
- There is no escape hatch command. A misroute requires rephrasing.

## Alternatives considered

- **Always send management context.** Rejected because it wastes tokens and grows with the server.
- **Keyword prefilter instead of a model call.** Rejected because it misses requests phrased without words like create, channel, or role.
- **A lookup route for server-structure questions.** Rejected to keep the router small. Normal chat does not receive the full channel or role list.
- **OpenRouter model routing (`openrouter/auto`).** Rejected because it selects a model, not a context path, and does not solve context pollution.
- **An `/ask management:true` escape hatch.** Rejected to keep the interface small. The router failure path still falls back to chat.

## Consequences

- Every invoked message costs one extra small model call when management is enabled.
- Normal chat cannot answer questions that need the full server structure. The bot must not invent it.
- A misclassified management request is answered as chat. The user must rephrase.
- The router is a separate, testable unit in `agent/` and stays free of Discord types.
