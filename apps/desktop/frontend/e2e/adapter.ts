// TEST-ONLY: imported exclusively in Vite test mode. Never authenticates production.
import type { Bridge, Session } from "../src/bridge";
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
if (!window.__fixture?.missing) {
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
  const current = () => ({
    ...session,
    user: { ...session.user, role: window.__fixture?.role || "admin" },
    mustChangePassword: mustChange,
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
    return {
      session: {
        ...current(),
        expiresAt: window.__fixture?.expiresSoon
          ? new Date(Date.now() + 1500).toISOString()
          : session.expiresAt,
      },
    };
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
    async Inbox() {
      await wait();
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
      return { session: current() };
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
