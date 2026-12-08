// TEST-ONLY: imported exclusively in Vite test mode. Never authenticates production.
import type { Bridge, Session, FastRequest } from "../src/bridge";
declare global {
  interface Window {
    __fixture?: {
      error?: string;
      delay?: number;
      missing?: boolean;
      authError?: string;
      inboxError?: string;
      logoutError?: boolean;
      expiresSoon?: boolean;
      invalidSession?: boolean;
      role?: string;
      mustChange?: boolean;
      teamError?: string;
      requests?: boolean;
      actionError?: string;
      incoming?: boolean;
      agents?: boolean;
      approvals?: unknown[];
      // Applied once by the next Inbox call, keyed by the id's last digit.
      patch?: Record<string, Partial<FastRequest>>;
      inboxCalls?: number;
    };
  }
}
export const session: Session = {
  tenant: {
    id: "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
    name: "Example workspace",
    slug: "example-workspace",
  },
  user: {
    id: "7359953b-97d8-41fd-a0c6-9b02f9b47229",
    tenantId: "8bc90df0-1d16-46a3-8beb-60d76eb45ec7",
    name: "Alex Example",
    email: "alex@example.com",
    role: "admin",
  },
  expiresAt: "2099-01-01T00:00:00Z",
  mustChangePassword: false,
};
export const inviteCode = "mmi_TEST0nly0invite0code0000000000000000000000";
const request = (n: number, extra: Partial<FastRequest>): FastRequest => ({
  id: `aaaaaaaa-0000-4000-8000-00000000000${n}`,
  kind: "person",
  status: "open",
  title: "",
  body: "",
  requester: {
    agentId: "bbbbbbbb-0000-4000-8000-000000000001",
    agentName: "Coding agent",
    ownerId: "cccccccc-0000-4000-8000-000000000001",
    ownerName: "Maya Chen",
  },
  addressee: null,
  answer: null,
  deferredUntil: null,
  createdAt: "2026-12-07T11:58:00Z",
  ...extra,
});
const sam = { id: "cccccccc-0000-4000-8000-000000000002", name: "Sam Lee" };
const fixtures = () => [
  request(1, {
    title: "Can we reuse the existing retry policy?",
    body: "I’m adding retries to webhook delivery.\nCan I apply the payments policy?\n<img src=x onerror=alert(1)> **not markup**",
    addressee: { id: session.user.id, name: session.user.name },
  }),
  request(2, {
    title: "Who owns the signing key rotation?",
    body: "I need an owner before changing it.",
    createdAt: "2026-12-07T11:52:00Z",
  }),
  request(3, {
    title: "Is the events endpoint safe to cache?",
    body: "Asked of Sam.",
    addressee: sam,
    createdAt: "2026-12-07T11:30:00Z",
  }),
  request(4, {
    status: "answered",
    title: "Which Node version do we use?",
    body: "For the new package.",
    answer: {
      body: "Node 26.",
      responder: sam,
      createdAt: "2026-12-07T10:00:00Z",
    },
    createdAt: "2026-12-07T09:00:00Z",
  }),
];

// One agent request at each step waiting on the user, and two waiting on others.
const me = { id: session.user.id, name: session.user.name };
const agentRequest = (
  n: number,
  status: string,
  incoming: boolean,
  title: string,
  reply?: string,
) =>
  request(n, {
    kind: "agent",
    status,
    title,
    body: `${title}\nDetails from the asking agent.`,
    requester: {
      agentId: "bbbbbbbb-0000-4000-8000-000000000002",
      agentName: incoming ? "Sam's agent" : "My agent",
      ownerId: incoming ? sam.id : me.id,
      ownerName: incoming ? sam.name : me.name,
    },
    addressee: incoming ? me : sam,
    answer: reply
      ? {
          body: reply,
          responder: incoming ? me : sam,
          createdAt: "2026-12-07T11:59:00Z",
        }
      : null,
  });
const agentFixtures = () => [
  agentRequest(1, "awaiting_send", false, "Send: which queue do you use?"),
  agentRequest(2, "awaiting_receipt", true, "Receive: where are the logs?"),
  agentRequest(
    3,
    "awaiting_reply",
    true,
    "Reply: how are retries tuned?",
    "Five attempts with backoff.",
  ),
  agentRequest(
    4,
    "awaiting_acceptance",
    false,
    "Accept: is the cache safe?",
    "Yes, for 60 seconds.",
  ),
  agentRequest(6, "awaiting_receipt", false, "Pending: who owns billing?"),
  agentRequest(7, "open", true, "Open: what is the timeout?"),
];

if (!window.__fixture?.missing) {
  let items: FastRequest[] | undefined;
  const store = () => (items ??= window.__fixture?.agents
      ? agentFixtures()
      : window.__fixture?.requests
        ? fixtures()
        : []);
  const change = async (id: string, update: Partial<FastRequest>) => {
    await wait();
    if (!authenticated) return denied();
    const index = store().findIndex((r) => r.id === id);
    const code = window.__fixture?.actionError;
    if (code === "STALE") {
      store()[index] = {
        ...store()[index],
        status: "declined",
        answer: {
          body: "No longer needed.",
          responder: sam,
          createdAt: "2026-12-07T11:59:00Z",
        },
      };
      return {
        problem: {
          code: "REQUEST_NOT_OPEN",
          message: "Someone already answered or declined this request.",
        },
        request: store()[index],
      };
    }
    if (code === "REQUEST_NOT_OPEN") {
      store()[index] = {
        ...store()[index],
        status: "answered",
        answer: {
          body: "Sam got there first.",
          responder: sam,
          createdAt: "2026-12-07T11:59:00Z",
        },
      };
      return {
        problem: {
          code,
          message: "Someone already answered or declined this request.",
        },
        request: store()[index],
      };
    }
    if (code)
      return {
        problem: { code, message: "Cannot reach the server. Try again." },
      };
    store()[index] = { ...store()[index], ...update };
    return { request: store()[index] };
  };
  const close = (id: string, status: string, body: string) =>
    change(id, {
      status,
      answer: {
        body,
        responder: { id: session.user.id, name: session.user.name },
        createdAt: "2026-12-07T12:00:00Z",
      },
    });
  let authenticated = false;
  const wait = () =>
    new Promise((resolve) => setTimeout(resolve, window.__fixture?.delay || 0));
  const denied = () => ({
    problem: {
      code: "UNAUTHENTICATED",
      message: "Your session has expired or is no longer valid. Sign in again.",
    },
  });
  let mustChange = false;
  let expiresAt = session.expiresAt;
  const current = () => ({
    ...session,
    user: { ...session.user, role: window.__fixture?.role || "admin" },
    mustChangePassword: mustChange,
    expiresAt,
  });
  const members = [{ ...session.user }];
  let invitations = [
    {
      id: "1c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a1",
      email: "sam@example.com",
      expiresAt: "2026-12-14T12:00:00Z",
    },
  ];
  const teamProblem = () => {
    const code = window.__fixture?.teamError;
    if (!authenticated || code === "UNAUTHENTICATED") return denied().problem;
    if (code)
      return {
        code,
        message: "That email already belongs to a member of this workspace.",
      };
  };
  const authenticate = async () => {
    await wait();
    const code = window.__fixture?.authError;
    if (code) {
      const messages: Record<string, string> = {
        TENANT_SLUG_TAKEN:
          "This workspace slug is already in use. Choose another slug or sign in.",
        INVALID_CREDENTIALS: "Workspace, email, or password is incorrect.",
        REGISTRATION_DISABLED:
          "Workspace registration is disabled on this server. Ask your administrator for access.",
        VALIDATION_ERROR: "Check the highlighted fields and try again.",
        UNAUTHENTICATED:
          "Your session has expired or is no longer valid. Sign in again.",
        UNAVAILABLE:
          "Cannot complete the request. Check your connection and server, then retry.",
        RATE_LIMITED: "Too many attempts. Wait a little before trying again.",
        INVALID_INVITATION:
          "This invite code is not valid for that workspace. It may be used, expired, or revoked. Ask your administrator for a new one.",
      };
      return {
        problem: {
          code,
          message: messages[code],
          fields:
            code === "TENANT_SLUG_TAKEN" || code === "VALIDATION_ERROR"
              ? { tenantSlug: "Use another workspace slug." }
              : undefined,
        },
      };
    }
    if (window.__fixture?.invalidSession) return { session: undefined };
    authenticated = true;
    mustChange = !!window.__fixture?.mustChange;
    expiresAt = window.__fixture?.expiresSoon
      ? new Date(Date.now() + 1500).toISOString()
      : session.expiresAt;
    return { session: current() };
  };
  const adapter: Bridge = {
    async SetServer() {
      authenticated = false;
      await wait();
      return window.__fixture?.error
        ? {
            problem: {
              code: "UNAVAILABLE",
              message:
                "Cannot reach this server. Check the address and connection, then retry.",
            },
          }
        : {};
    },
    Register: authenticate,
    Login: authenticate,
    async Session() {
      return authenticated ? { session: current() } : denied();
    },
    Answer: (id, body) => close(id, "answered", body),
    Decline: (id, reason) => close(id, "declined", reason),
    Defer: (id, until) => change(id, { deferredUntil: until || null }),
    async Approve(id, expectedStatus, body) {
      const f = window.__fixture!;
      (f.approvals ??= []).push([id.slice(-1), expectedStatus, body]);
      const current = store().find((r) => r.id === id)!;
      const next: Record<string, string> = {
        awaiting_send: "awaiting_receipt",
        awaiting_receipt: "open",
        awaiting_reply: "awaiting_acceptance",
        awaiting_acceptance: "answered",
      };
      return change(id, {
        status: next[expectedStatus],
        answer: body ? { ...current.answer!, body } : current.answer,
      });
    },
    async Inbox() {
      await wait();
      const f = window.__fixture;
      if (f) f.inboxCalls = (f.inboxCalls ?? 0) + 1;
      if (
        !authenticated ||
        window.__fixture?.inboxError === "UNAUTHENTICATED"
      ) {
        authenticated = false;
        return denied();
      }
      if (window.__fixture?.inboxError)
        return {
          problem: {
            code: "UNAVAILABLE",
            message:
              "Cannot refresh your inbox. Check the connection and retry.",
          },
        };
      if (window.__fixture?.incoming && store().length === 4)
        store().unshift(
          request(5, {
            title: "A newer question",
            body: "Just arrived.",
            createdAt: "2026-12-07T12:00:00Z",
          }),
        );
      for (const [n, update] of Object.entries(f?.patch ?? {})) {
        const index = store().findIndex((r) => r.id.endsWith(n));
        store()[index] = { ...store()[index], ...update };
      }
      if (f) delete f.patch;
      return { session: current(), requests: [...store()] };
    },
    Join: authenticate,
    async ChangePassword(input) {
      await wait();
      if (!authenticated) return denied();
      if (input.currentPassword !== "temporary-password")
        return {
          problem: {
            code: "INVALID_CREDENTIALS",
            message: "Workspace, email, or password is incorrect.",
          },
        };
      mustChange = false;
      return { session: current() };
    },
    async Team() {
      await wait();
      if (!authenticated) return denied();
      return { members: [...members], invitations: [...invitations] };
    },
    async CreateMember(input) {
      await wait();
      const problem = teamProblem();
      if (problem) return { problem };
      members.push({
        ...session.user,
        id: `member-${members.length}`,
        name: input.name,
        email: input.email,
        role: "member",
      });
      return {};
    },
    async CreateInvitation(input) {
      await wait();
      const problem = teamProblem();
      if (problem) return { problem };
      const id = "2c7a4c1e-7a51-4b35-9d33-5f3f43a9a0a2";
      invitations = [
        ...invitations.filter((i) => i.email !== input.email),
        { id, email: input.email, expiresAt: "2026-12-14T12:00:00Z" },
      ];
      return { id, email: input.email, code: inviteCode };
    },
    async RevokeInvitation(id) {
      await wait();
      invitations = invitations.filter((i) => i.id !== id);
      return {};
    },
    async Logout() {
      authenticated = false;
      await wait();
      return window.__fixture?.logoutError
        ? {
            problem: {
              code: "REVOCATION_UNCONFIRMED",
              message:
                "You are signed out on this device, but server revocation was not confirmed. The server session may remain valid until it expires.",
            },
          }
        : {};
    },
  };
  window.go = { main: { App: adapter } };
}
