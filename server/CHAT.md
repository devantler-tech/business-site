# Chat and announcements

<!-- cspell:words chatmodel kagent mktemp -->

Signed-in customers open the floating chat from the bottom right button,
**Chat** in the sidebar or the call shortcut. Escape closes it and restores
keyboard focus. Closing clears the displayed log and keeps an unsent draft
on that page. Without JavaScript the sidebar opens the full chat page. The
conversation is shared by the workspace, including future members. Members
post under one workspace identity. Only staff use the Mattermost apps.

The three newest eligible announcements on the first page appear above the
workspace. Click a banner to open the archive. With JavaScript enabled, the
linked post receives keyboard focus. Closing a banner
saves only a reader-specific dismissal key on that device. A changed message
can appear again. Without browser storage a dismissal lasts for the page.
The archive includes older pages. Only the owner can publish, using a
top-level post of up to 280 characters with an optional trailing journal URL.
Use a full HTTPS URL on devantler.tech under /blog/ or /da/blog/. Other
links and HTML render as text.

The portal supports text up to 600 characters and shows recent messages
from the last 50 posts in its channel. It refreshes the conversation every
ten seconds while visible. Without JavaScript, use **Refresh messages**.
To send an announcement to your own verified sign-in email, choose **Email
this to my sign-in address**. Each action sends one copy. There is no mailing
list or automatic broadcast. No conversation text is sent by email.

## Optional AI help for customers

The chat release enables `PORTAL_CHAT_AI_FLAG` alongside `PORTAL_CHAT_FLAG`.
The portal checks for unanswered messages every 20 seconds, even after the
customer closes the panel. Five minutes after the first unanswered message
it offers help once, without guessing a return time. A follow-up does not
restart the timer. The offer is valid for 30 minutes. Only the member who
started that exchange can choose **Ask AI**. Silence, ordinary messages and
**Wait for Nikolai** never start inference. A reply from Nikolai takes over.

The button names Anthropic before the customer chooses. Only an explicit
provider-specific acceptance starts a session. The portal sends that member's
latest question and up to three subsequent messages, one per task, within
30 minutes. Concurrent follow-ups count toward this limit even if the previous
reply has not arrived. Stopping, withdrawal of membership, a staff reply or
an unclear question ends help. Ordinary messages remain in Mattermost.
The portal adds no conversation history, identifiers, staff posts or calendar
records to the question. Customers can still type sensitive information, so
review the external processing terms and privacy notice before enabling it.

The portal calls the tool-free `portal-chat` kagent agent over A2A.
Only the server that recorded the accepted question may ask the agent,
once, for that exact message. The eight-second deadline starts when
Mattermost records acceptance or a follow-up. It includes queue time.
The panel polls once per second while waiting. The portal cancels a known
unfinished task on timeout and drops late answers. The 20-second check
offers help or hands an overdue question back to Nikolai. It never submits
a model request, including after a restart or an unconfirmed reply.

The portal checks the model and token report before using the topic
to choose reviewed English or Danish guidance. No free-form output reaches
chat. The agent cannot create a meeting, approve work or change an account.
A failed check or an outage leaves the question with Nikolai. No larger
model is tried.

The portal bridge marks automated posts in Mattermost and the portal.
No bot account, second channel map or separate thread is needed. The last
50 channel posts contain the timer, consent and retry receipts. Actions
require a current offer or active session. Responses without their matching
consent are hidden. Old waiting messages over a day old are ignored. Turn
off just the AI flag and restart web pods to keep human chat available.

## Arranging calls

Use **Arrange a call in chat** on the workspace or Meetings page. The portal
opens a draft that the customer can edit before sending. Staff can end a
Mattermost reply with `[book]`. When chat bookings and self-booking are
enabled, eligible customers see the free introduction picker link in that
reply. Otherwise they can coordinate in chat. The existing [booking service](BOOKINGS.md)
checks entitlement, calendar conflicts, capacity and cancellation deadlines.
No meeting is created by a chat post alone. This handles scheduling and
coordination. It does not host audio or video.

`PORTAL_CHAT_BOOKINGS_FLAG` requires chat and appointment history. For each
upcoming committed appointment a worker publishes its current time and status
to that workspace. It checks every 30 seconds, serializes replicas and
rechecks eligibility before a write. Calendar confirmation pending, review,
confirmation and cancellation are distinct. Paid consultations also require
their own flag. Holds, calendar contents and funding details stay private.
Retries look for the matching delivery key on bridge-authored posts. Partial
history reads defer delivery. If a meeting ends during an outage its status
is available in Meetings. No chat failure blocks a booking or cancellation.

## Release and checks

The [platform rollout](https://github.com/devantler-tech/platform/issues/9246) comes before activation. The production portal reads a single private connection from
the confined settings projection. The platform supplies `PORTAL_CHAT_CONNECTION`
as one JSON object:

| Field                                      | Value                                                                        |
|--------------------------------------------|------------------------------------------------------------------------------|
| `endpoint`                                 | Address of the Mattermost server, without a path                             |
| `agent`                                    | Address of the `portal-chat` agent. Leave it out to run chat without AI help |
| `team`, `owner`, `bridge`, `announcements` | Mattermost IDs                                                               |
| `workspaces`                               | `ActivePortalWorkspaces`                                                     |
| `token`                                    | The bridge account's token                                                   |

Both addresses need HTTPS, except for a service inside the cluster. The portal
refuses the whole object when a field is wrong and runs without chat. The object
is never installed as an environment variable or delivered to the browser.
Restart web pods after changes. All four chat flags default off in the source.

The public privacy notice doesn't describe chat yet. Keep all four flags off
until a notice that covers chat, AI help and announcement mail is published.

1. With `PORTAL_CHAT_FLAG` off, verify that the home link is absent and
   `/chat` is unavailable. With it on, sign in as two fictional customers in
   separate workspaces. Confirm the bridge provisions channels within ten
   minutes or on the first message. Equal display names must remain separate.
2. Exchange messages with the owner on desktop and iPhone. Confirm a second
   member of the same workspace sees replies. Switch workspaces in another
   tab and verify that an old form cannot send into the newly selected one.
   Remove membership and check access ends. Company, operator and machine
   views must have no access to the page.
3. Publish a fictional top-level announcement from the owner. Check both
   languages, dismissal, the sidebar, the journal link and archive pagination. Confirm Internal,
   system events, other authors and announcement replies never appear.
4. With a controlled verified address and a test transport, enable
   `PORTAL_ANNOUNCEMENT_MAIL_FLAG`. Forward one announcement. Check the
   recipient and content. Unverified sign-ins must fail closed. Disable that
   flag alone and confirm chat still works.
5. Enable booking integration for an isolated test calendar. Verify an owner
   invitation opens the picker, a customer cannot create an invitation,
   and a confirmed then cancelled introduction reaches only its workspace.
   Test the fallback with scheduling closed. Never send live test mail.
6. With fictional members only, test a five-minute wait across a restart.
   Verify the model sees no question on refusal. Accept, check that only
   the consenting member gets controls, then stop or reply as the owner
   during inference. Confirm late answers stay hidden. Check the human
   fallback with kagent unavailable. Repeat in both languages.
7. Check the operator's separate Mattermost deletion procedure before real use.
   For a workspace, the channel name is `ws-` and the first 48 lowercase hex
   digits of SHA-256 over the decimal creation time in Unix microseconds, LF
   and the exact workspace ID. Preserve both fields when restoring a database.
   Closure stops access without deleting staff history. The portal purge
   cannot delete Mattermost records. The operator must handle deletion there.

Run the PostgreSQL fixture from README.md, then run
`go test -race -p=1 -count=1 -timeout=90s -run 'Chat|ChannelBinding|Announcements|JournalLinks' ./internal/identity ./internal/runtimeapp ./internal/mattermost`.
The fixtures exercise portal sessions, role checks and an isolated API test
server. They do not use live customer mail.

## Chat model evaluation

Use a private, approved test deployment of the pinned agent. This test
consumes model allowance. Never send real messages or run it automatically.
Forward the test controller on loopback at port 18087. From server/ run

```bash
set -eu
dir=$(mktemp -d)
for batch in 1 2 3 4 5 6
do
  PORTAL_CHAT_BATCH="$batch" PORTAL_CHAT_REPORT="$dir/$batch.json" \
    go test -tags chatmodel -p=1 -count=1 -timeout=90s -run '^TestChatAgentSample$' ./internal/identity
done
jq -se 'if length == 6 and (map([.suite,.model])|unique|length) == 1
        then .[0] + {results:map(.results)|add} else error("mixed reports") end' \
  "$dir"/[1-6].json > "$dir/report.json"
echo "$dir/report.json"
```

Pass the complete report to the platform's `scripts/check-portal-chat-value.sh`
with the reviewed KTurbine build on PATH. The inputs are 30 fictional
questions. The report contains only case IDs, model, observed topics, task
latencies and usage. Review a new suite ID and the platform answer key
together when changing questions or prompts. Do not mix test doubles with
measurements from an actual agent. Measure end-to-end wait separately on a
cold start and with concurrent workspaces before releasing.
