# Visual baseline review

Implementation-agent review, 2026-12-07. Independent QA/user approval remains
separate. Opened every PNG using the image reader, not just snapshot assertions.

Environment: Playwright 1.65.2, Chromium revision 1255 / 159.0.8154.6, Linux,
1440×960, scale 1, bundled Geist 5.2.8, en-US, UTC, light/reduced-motion.
No dynamic time strings or fake request records are rendered.

Reviewed baselines:
- `shell.spec.ts-snapshots/server-linux.png`: split dark-green identity and white
  form panel; readable server hint and keyboard-focused heading without extra
  decorative focus rectangle.
- `registration.spec.ts-snapshots/registration-linux.png`: newly designed matching
  form (not an existing Pencil registration design), all labels/hints/actions
  and footer fit at the desktop viewport.
- `registration.spec.ts-snapshots/registration-duplicate-linux.png`: safe error
  summary, field-specific slug error, retained safe values, cleared password.
  Tightened registration spacing after first review to keep actions visible.
- `auth.spec.ts-snapshots/login-linux.png`: explicit workspace slug, clear server
  change action, transient-session explanation, no fake remember-me/reset links.
- `auth.spec.ts-snapshots/login-invalid-linux.png`: generic non-enumerating error,
  intact labels and empty password, recoverable action.
- `auth.spec.ts-snapshots/login-pending-linux.png`: empty password, disabled inputs
  and actions, clearly labeled pending submit.
- `auth.spec.ts-snapshots/fast-track-empty-linux.png`: real fixture workspace/user
  metadata, zero inbox, honest first-slice limitations, no demo requests or dead
  worker/knowledge/settings controls.

Compared the original Pencil Login, Desktop Inbox and Quick Reply frames via
Pencil MCP. Preserved the neutral/green palette, Geist, split login layout,
dark workspace sidebar and quiet inbox header. Omitted native-looking fake window
controls and unsupported Fast Track reply UI. No clipping/overlap found in the
final reviewed images. Small windows may scroll; controls remain in document flow.

Regenerate only intentionally:
`npm run test:e2e -- --update-snapshots`, then open/review each changed PNG and
record why it changed. Normal `make test-ui` and `make test-visual` never update.

## 2026-12-07: password hint wording

Replaced "12–128 UTF-8 bytes" with plain language. Comparison failed for exactly
five images before the update; server and Fast Track baselines were unchanged.
Opened each regenerated PNG:

- `registration-linux.png`, `registration-duplicate-linux.png`: hint reads "Use
  at least 12 characters. Your password is not saved on this device." on one
  line; duplicate-slug error, cleared password and actions unchanged.
- `login-linux.png`, `login-invalid-linux.png`, `login-pending-linux.png`: hint
  reads "Your password is not saved on this device."; no length rule on login.

No clipping or layout shift seen. Known capture detail, also present in the
previous baseline: `registration-linux.png` shows the submit button in its hover
color because the pointer rests there after the preceding navigation click.

## 2026-12-07: members slice

Opened every new or changed PNG.
- New `join-linux.png`, `change-password-linux.png`, `members-invite-linux.png`
  (full page; shows a fake test code): labels, hints and actions visible, no
  clipping.
- Login and registration baselines: only the links under the submit button
  changed ("Join with invite code", "Create a workspace", "Back to sign in").
- `fast-track-empty-linux.png`: navigation items are now buttons; admins see
  Members.

## 2026-12-07: Fast Track inbox

Compared with the Pencil `Fast Track — Desktop Inbox` frame (via Pencil MCP).
Search, evidence, delegate and knowledge publishing are omitted (not in v1).
- `inbox-linux.png` (1440×960): list, detail, answer, decline, defer; the
  markup-like agent text appears literally.
- `inbox-not-open-linux.png` (900×700): the first capture wrapped tab labels and
  put the "already answered" message below the winning answer; both fixed and
  re-reviewed. The unsent text continues below the fold and the pane scrolls.
- `fast-track-empty-linux.png`: three empty tabs and "Your inbox is clear".

## 2026-12-08: agent request approvals (awaiting human review)

New baselines in `approvals.spec.ts-snapshots/`; no existing baseline changed.
The implementation agent opened each one; **no person has approved them yet**.

- `approve-send-linux.png`, `approve-receipt-linux.png`: step explanation,
  approve and decline.
- `approve-reply-linux.png`: editable draft reply.
- `accept-reply-linux.png`: reply marked unaccepted, with accept and decline.
- `waiting-on-others-linux.png`: Waiting tab, no actions.

The Pencil file has no approval frames; these reuse the inbox layout.
