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
};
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
    return {
      session: {
        ...session,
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
      return authenticated ? { session } : denied();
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
      return { session };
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
