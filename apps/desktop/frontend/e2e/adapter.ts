// TEST-ONLY: imported exclusively in Vite test mode. Never authenticates production.
import type { Bridge, Session } from "../src/bridge";
declare global {
  interface Window {
    __fixture?: {
      error?: string;
      delay?: number;
      missing?: boolean;
      authError?: string;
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
  const adapter: Bridge = {
    async SetServer() {
      await new Promise((resolve) =>
        setTimeout(resolve, window.__fixture?.delay || 0),
      );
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
    async Register() {
      await new Promise((resolve) =>
        setTimeout(resolve, window.__fixture?.delay || 0),
      );
      const code = window.__fixture?.authError;
      if (code)
        return {
          problem: {
            code,
            message:
              code === "TENANT_SLUG_TAKEN"
                ? "This workspace slug is already in use. Choose another slug or sign in."
                : "Check the highlighted fields and try again.",
            fields: { tenantSlug: "Use another workspace slug." },
          },
        };
      return { session };
    },
  };
  window.go = { main: { App: adapter } };
}
