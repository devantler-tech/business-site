# Workspace support chat

Visitors reach Nikolai through a single button at the bottom right of signed-in customer pages.
The conversation is shared with the active workspace. A human reply in the designated thread
ends assistant participation. Regular project requests and approvals continue to use their forms.

## Before enabling

Use a fictional workspace for the first check. Keep the production flag off until the
integration has passed the signed-in journey and the privacy notice covers the new flow.

1. Prepare one private Mattermost channel per workspace. Create a dedicated root post in
   each channel. Only owner replies in its thread appear as human replies. Keep internal
   notes outside this thread. Never reuse a thread or channel for another customer.
2. Use separate Mattermost identities for the owner, the portal relay and the AI assistant.
   The relay reads and posts only in the configured support channels. Bind the assistant
   to explicit mentions from this relay in the configured thread. It must verify the latest
   consent event, use only the opted-in exchange and stop on owner takeover or withdrawal.
   Disable autonomous channel monitoring and unsolicited replies. The portal sends no
   customer data directly to a model.
3. Mount a private JSON projection at `/run/secrets/portal-support-chat/config.json`.
   Use the runtime's restricted projection ownership and modes. Supply the HTTPS server
   origin in `Origin`, the relay credential in `Token`, the three account IDs in
   `RelayID`, `OwnerID` and `AgentID`, and the assistant username without @ in
   `AgentName`. Map durable client IDs under `Workspaces` to objects containing
   `Channel` and `Root` post identifiers. The browser never supplies a channel or root.
4. Set `ReturnAt` to an operator-confirmed RFC 3339 timestamp with an offset. Omitted
   and expired estimates produce an honest unknown-time message. The worker rereads
   the projection, so changes do not require a restart.
5. The production capability `portal-support-chat` uses `PORTAL_SUPPORT_CHAT_FLAG`.
   It defaults off. A missing projection, invalid mapping or unavailable flag also denies access.

## Acceptance checks

- In English and Danish, open the launcher on a phone and desktop. Send a test message,
  close the panel and confirm a reply in the Mattermost thread appears after reopening.
  Check Escape and return focus. Reload and verify the same history.
- Try two workspace sessions and a stale tab. A workspace change, logout or revoked
  membership must prevent reading or submitting through the old panel.
- Send a second message four minutes into the wait. Only the first message starts the timer.
  Reply as the owner just before five minutes and check that no offer appears. Repeat without
  replying. Expect one automated notice after five minutes plus the worker sweep interval.
- Check that silence and decline produce no assistant invocation. Accept explicitly and
  check the relay mentions the configured assistant. Stop help or reply as the owner and
  confirm a late bot response stays hidden. Retry an interrupted submission with the same nonce.
- Verify that unrelated posts, the root itself and other authors stay private. Change the
  projection to point at a mismatched root and check that posting fails closed.

Thread reads are bounded at 4 MiB. Rotate to a new dedicated support thread between
conversations before that limit. The workspace chat is unavailable on incomplete reads.
