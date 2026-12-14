# 0072 · A person can bring their own model keys, and choose the model their chat starts with

**Status:** Accepted · 2026-12-14, Tornike's decision on how people use their own AI accounts in
CoDNA. Amends [0050](0050-a-person-can-talk-to-codna-in-a-chat.md) and
[0026](0026-scripts-ask-a-model.md) only where noted. Built for the chat; automations' asks
still run on the instance's keys.

## Context

Every model call CoDNA makes runs on a key management added for the instance, within a monthly
budget. People who already pay a model provider asked to use that instead: their own Claude,
ChatGPT or Gemini account, with the model they like.

What a provider allows decides how. Anthropic forbids third-party products from offering Claude.ai
sign-in or routing calls through a person's Claude Pro or Max plan; the sanctioned way to use a
Claude plan with CoDNA is CoDNA's connector inside Claude, which already works. OpenAI's "Sign in
with ChatGPT" lets a person's ChatGPT plan pay for calls, but a hosted, paid product must join a
waitlist first. GitHub's Copilot SDK lets a product run on a person's Copilot plan through a GitHub
OAuth App. Every provider sells API keys to anyone, and all three that CoDNA speaks list the models
a key reaches.

## Decision

1. **A person may keep one API key per provider** (Anthropic, OpenAI, Gemini), once management
   switches it on for the instance (`model.own_keys`, off until then: the person's pages then go to
   a provider management did not choose). A key is sealed like the instance's, never read back, its
   person included, and audited as `model.own_key` without it.
2. **A key is checked before it is kept.** CoDNA asks the provider which models it reaches; a key
   the provider refuses is not kept. The models a chat can talk to are kept with it (no speech,
   pictures, embeddings, nor OpenAI's models that answer only through its Responses API), and
   checked again when the person asks.
3. **Their chat offers those models beside the instance's,** named `own:provider/model`, so a
   conversation, its waiting changes and its sub-sessions keep running on the same key.
4. **What runs on a person's key counts against no budget** of CoDNA's: not theirs, their group's,
   nor the instance's. Their provider bills them. Each use is still recorded, with its cost at list
   price where CoDNA knows one (`chat_uses.own_key`), so they and management see it. A person whose
   chat budget is spent, or who has none, still chats on their own key.
5. **A person chooses the model their chat starts with**, theirs or one the instance gives them.
   The choice is kept on the server, so the web app and the desktop app start with the same one; a
   model since gone falls back to the default.
6. Everything else that calls a model (automations' asks, memory, improving an agent, asking an
   agent, keepers) still runs on the instance's keys and budget.

## Consequences

- `GET /api/me/model-keys` answers whether own keys are allowed, the person's keys with their
  models (never a key) and their chosen model; `PUT /api/me/model-keys/{provider}` `{"key"}` keeps
  one, `POST …/check` asks the provider again, `DELETE` forgets it. `PUT /api/chat/model`
  `{"model"}` keeps the chosen model. `GET /api/chat` lists own models among `models`, and
  `own_keys` says the person may add some.
- Management switches it with `codna model set --own-keys on|off` or `PATCH /api/manage/model`
  `{"own_keys": true}`; keys already kept stay, unused, while it is off.
- Management's usage lists own-key uses under their `own:` model, apart from what the budget paid.

## Alternatives rejected

- **Signing in with a Claude plan.** Anthropic's terms forbid it for a product like CoDNA.
- **Waiting for "Sign in with ChatGPT".** Hosted products are on a waitlist; keys work today, and
  plan sign-in can join them as another kind of own key when OpenAI admits CoDNA.
- **Own keys on by default.** A bank's management decides where its pages may go.
- **A list of models the person types.** The provider's own list is always right, and checking it
  catches a mistyped or revoked key at once.
