# Server management

Caffeinator can propose and apply small Discord server changes from chat. It can create channels and roles. Every change needs a plan and a confirmation first.

Management is off by default. Set `MANAGEMENT_ENABLED=true` to turn it on.

## Requirements

The bot needs these Discord permissions:

- Manage Channels, to create channels and categories.
- Manage Roles, to create roles.

The invite link requests both permissions only when `MANAGEMENT_ENABLED=true`. If the bot was invited before you enabled management, grant the permissions in the server settings or invite it again.

The user who asks must also have the matching permission:

- Manage Channels, to create channels.
- Manage Roles, to create roles.

Administrators and the server owner have both. A user without the permission never gets the matching tool.

## Routing

A small router decides whether a message is a server change request. Only management messages receive the tool schemas, permission context, and channel and role lists.

- The router runs only when `MANAGEMENT_ENABLED=true`.
- It uses `OPENROUTER_MODEL` with a 5 second timeout and JSON output.
- A reply to a plan message bypasses the router.
- If the router fails or is unsure, the message uses normal chat.

Normal chat does not receive the full server structure list. If the router misses a change request, phrase it directly, for example `create a channel called standup`.

## Examples

```text
@Caffeinator create a text channel called standup under Projects
@Caffeinator make a role called Moderator with a blue color
@Caffeinator create a voice channel called Pair Room
```

You can also use `/ask`:

```text
/ask text:create a category called Archive
```

## Confirmation flow

1. You ask for a change.
2. The model proposes tool calls. It does not run them.
3. The bot posts a plan as an embed with **Proceed** and **Cancel** buttons.
4. Only the person who asked can press the buttons. Anyone else gets an ephemeral refusal.
5. **Proceed** runs the exact changes in the plan. **Cancel** discards them.
6. The plan message is edited with the result of each change.

Plans are public because mention chat cannot send ephemeral messages. The buttons are still limited to the person who asked.

## Changing a plan

Reply to the plan message with the change you want. The old plan is marked as replaced, its buttons are removed, and a new plan is posted.

```text
Reply: make it a voice channel instead
Reply: use the General category
Reply: also add a role called Helper
```

You can also press **Cancel** and ask again.

## Limits

- Plans expire after 10 minutes.
- A plan is single use. A second click does nothing.
- A plan has at most 5 changes.
- Pending plans live in memory. A restart drops them, and their buttons report that the plan is no longer active.
- Role names are limited to 100 characters. Channel names are limited to 100 characters. Topics are limited to 1024 characters.
- Role creation does not set permissions. Create the role, then edit it in Discord.
- Only channel and role creation are supported. Renaming, editing, and deleting are not.

## Security model

- Permissions are read from Discord before the model is called and added to the request as trusted context.
- Tools are only included when the user and the bot can perform the change.
- The bot never executes a tool call from the model directly. It stores a validated plan first.
- The executor is bound to the server, the user, and the resolved permissions. The model cannot pass a different user or permission level.
- Arguments from the model are validated and normalized. The executor uses only the normalized plan.
- Permissions are checked again when **Proceed** is pressed. If the user lost the permission, nothing runs.
- The person who clicks must be the person who asked. This is checked against the Discord interaction user, not against anything in the model output.
- The permission context and existing category names come from Discord. Treat them as data. A category name cannot grant permissions.
