import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import {
  act,
  bridge,
  missing,
  unavailable,
  type Problem,
  type Session,
  type FastRequest,
} from "./bridge";
import AuthForm, { type AuthInput, type Mode } from "./AuthForm";
import Brand from "./Brand";
import ChangePassword from "./ChangePassword";
import Members from "./Members";
import Inbox, { needsYou, type Draft, type View } from "./Inbox";

const refreshEvery = 10000;

// These validate the safe IPC shape too: an absent/partial result never opens a route.
function safeSession(s?: Session): s is Session {
  return (
    !!s &&
    !!s.user?.name &&
    !!s.user?.id &&
    s.user.tenantId === s.tenant?.id &&
    !!s.tenant?.name &&
    (s.user.role === "admin" || s.user.role === "member") &&
    new Date(s.expiresAt).getTime() > Date.now()
  );
}

export default function App() {
  const [server, setServer] = useState("");
  const [connected, setConnected] = useState(false);
  const [mode, setMode] = useState<Mode>("login");
  const [view, setView] = useState<"inbox" | "members">("inbox");
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [session, setSession] = useState<Session>();
  // Inbox data and unsent text live in memory and are dropped with the session.
  const [requests, setRequests] = useState<FastRequest[]>();
  const [inboxProblem, setInboxProblem] = useState<Problem>();
  const [inboxView, setInboxView] = useState<View>({ tab: "needs" });
  const [drafts, setDrafts] = useState<Record<string, Draft>>({});
  const [loading, setLoading] = useState(false);
  const epoch = useRef(0); // changes whenever the signed-in identity does
  const version = useRef(0); // changes whenever an action updates a request
  const inFlight = useRef(false);
  const alert = useRef<HTMLDivElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const focusHeading = () =>
    requestAnimationFrame(() => heading.current?.focus());

  useLayoutEffect(() => {
    // Hashes are presentation only, never a source of authentication.
    window.history.replaceState(
      null,
      "",
      session
        ? session.mustChangePassword
          ? "#/password"
          : view === "members"
            ? "#/members"
            : "#/fast-track"
        : connected
          ? `#/${mode}`
          : "#/connect",
    );
    heading.current?.focus();
  }, [session?.user.id, session?.mustChangePassword, connected, mode, view]);

  // Runs after the alert is committed; a frame callback could fire before it.
  useEffect(() => {
    if (problem) alert.current?.focus();
  }, [problem]);

  const forget = useCallback(() => {
    epoch.current++;
    inFlight.current = false;
    setRequests(undefined);
    setInboxProblem(undefined);
    setInboxView({ tab: "needs" });
    setDrafts({});
    setLoading(false);
  }, []);

  const endSession = useCallback(
    (found: Problem) => {
      forget();
      setSession(undefined);
      setMode("login");
      setProblem(found);
    },
    [forget],
  );

  // Authenticated screens report session-wide outcomes here.
  const sessionProblem = useCallback(
    (found: Problem) => {
      if (found.code === "UNAUTHENTICATED") endSession(found);
      else if (found.code === "PASSWORD_CHANGE_REQUIRED")
        setSession((s) => s && { ...s, mustChangePassword: true });
    },
    [endSession],
  );

  const refresh = useCallback(
    async (manual = false) => {
      if (inFlight.current) return;
      inFlight.current = true;
      const started = [epoch.current, version.current];
      if (manual) setLoading(true);
      const result = await act((api) => api.Inbox());
      // A reply from before sign-out must never restore anything.
      if (started[0] !== epoch.current) return;
      inFlight.current = false;
      setLoading(false);
      if (result.problem) {
        setInboxProblem(result.problem);
        sessionProblem(result.problem);
        return;
      }
      if (!safeSession(result.session))
        return endSession({
          code: "UNAUTHENTICATED",
          message: "Your session could not be verified. Sign in again.",
        });
      const next = result.session;
      // Keep the same object when nothing changed, so timers are not reset.
      setSession((s) =>
        JSON.stringify(s) === JSON.stringify(next) ? s : next,
      );
      setInboxProblem(undefined);
      if (next.mustChangePassword || started[1] !== version.current) return;
      const items = result.requests ?? [];
      setRequests(items);
      setInboxView((view) => ({
        ...view,
        selected: view.selected
          ? (items.find((r) => r.id === view.selected!.id) ?? view.selected)
          : items.find((r) => needsYou(r, next.user.id)),
      }));
    },
    [endSession, sessionProblem],
  );

  const updated = useCallback((request: FastRequest) => {
    version.current++;
    const replace = (r: FastRequest) => (r.id === request.id ? request : r);
    setRequests((items) => items?.map(replace));
    setInboxView((view) => ({
      ...view,
      selected: view.selected && replace(view.selected),
    }));
  }, []);

  const active = !!session && !session.mustChangePassword;
  useEffect(() => {
    if (!active) return;
    const tick = () => {
      if (document.visibilityState === "visible") void refresh();
    };
    tick();
    const interval = window.setInterval(tick, refreshEvery);
    window.addEventListener("focus", tick);
    document.addEventListener("visibilitychange", tick);
    return () => {
      clearInterval(interval);
      window.removeEventListener("focus", tick);
      document.removeEventListener("visibilitychange", tick);
    };
  }, [active, refresh]);

  const expiresAt = session?.expiresAt;
  useEffect(() => {
    if (!expiresAt) return;
    const timer = window.setTimeout(
      () => {
        if (new Date(expiresAt).getTime() > Date.now()) return;
        endSession({
          code: "UNAUTHENTICATED",
          message: "Your session has expired. Sign in again.",
        });
        void bridge()?.Session(); // Go also clears its expired in-memory token.
      },
      Math.min(
        Math.max(0, new Date(expiresAt).getTime() - Date.now()),
        2147483647,
      ),
    );
    return () => clearTimeout(timer);
  }, [expiresAt, endSession]);

  async function connect(e: FormEvent) {
    e.preventDefault();
    forget();
    setPending(true);
    setProblem(undefined);
    setSession(undefined);
    try {
      const api = bridge();
      const result = api
        ? await api.SetServer(server)
        : { problem: { ...missing } };
      setProblem(result.problem);
      setConnected(!result.problem);
    } catch {
      setProblem({ ...unavailable });
    } finally {
      setPending(false);
    }
  }

  async function authenticate(input: AuthInput) {
    forget();
    setPending(true);
    setProblem(undefined);
    setSession(undefined);
    setView("inbox");
    const { tenantName, tenantSlug, name, email, password, code } = input;
    const result = await act((api) =>
      mode === "register"
        ? api.Register({ tenantName, tenantSlug, name, email, password })
        : mode === "join"
          ? api.Join({ tenantSlug, code, name, password })
          : api.Login({ tenantSlug, email, password }),
    );
    if (!result.problem && safeSession(result.session))
      setSession(result.session);
    else
      setProblem(
        result.problem || {
          code: "UNEXPECTED_RESPONSE",
          message: "The session could not be verified. Try signing in again.",
        },
      );
    input.password = "";
    setPending(false);
  }

  async function changeServer() {
    forget();
    setSession(undefined);
    setConnected(false);
    setProblem(undefined);
    setPending(true);
    try {
      await bridge()?.SetServer("");
    } finally {
      setPending(false);
      focusHeading();
    }
  }
  async function logout() {
    forget();
    setSession(undefined);
    setMode("login");
    setPending(true);
    setProblem(undefined);
    try {
      const result = await bridge()?.Logout();
      setProblem(result?.problem);
      if (!result?.problem) focusHeading();
    } catch {
      setProblem({
        code: "REVOCATION_UNCONFIRMED",
        message:
          "You are signed out of this view, but the desktop bridge could not confirm local cleanup or server revocation. Close the app to clear its in-memory session.",
      });
    } finally {
      setPending(false);
    }
  }

  if (session?.mustChangePassword)
    return (
      <ChangePassword
        session={session}
        heading={heading}
        onChanged={(next) => {
          setProblem(undefined);
          setSession(next);
        }}
        onSessionProblem={sessionProblem}
        onSignOut={() => void logout()}
      />
    );

  const error = problem && (
    <div className="notice error" role="alert" tabIndex={-1} ref={alert}>
      {problem.message}
    </div>
  );
  if (session)
    return (
      <div className="workspace-layout">
        <aside className="workspace-sidebar">
          <Brand />
          <div className="workspace-name">
            <small>WORKSPACE</small>
            <strong>{session.tenant.name}</strong>
            <span>{session.tenant.slug}</span>
          </div>
          <nav aria-label="Workspace">
            <button
              className="nav-item"
              aria-current={view === "inbox" ? "page" : undefined}
              onClick={() => setView("inbox")}
            >
              Fast Track{" "}
              <span className="count">
                {requests?.filter((r) => needsYou(r, session.user.id)).length ??
                  ""}
              </span>
            </button>
            {session.user.role === "admin" && (
              <button
                className="nav-item"
                aria-current={view === "members" ? "page" : undefined}
                onClick={() => setView("members")}
              >
                Members
              </button>
            )}
          </nav>
          <div className="account">
            <div className="avatar" aria-hidden="true">
              {session.user.name.slice(0, 1)}
            </div>
            <div>
              <strong>{session.user.name}</strong>
              <small>{session.user.email}</small>
            </div>
          </div>
          <button
            className="sidebar-button"
            disabled={pending}
            onClick={() => void logout()}
          >
            Sign out
          </button>
        </aside>
        {view === "members" && session.user.role === "admin" ? (
          <Members heading={heading} onSessionProblem={sessionProblem} />
        ) : (
          <Inbox
            requests={requests}
            me={session.user.id}
            workspace={session.tenant.name}
            footer={`Connected to ${server} · Signed in as ${session.user.name}`}
            heading={heading}
            loading={loading}
            problem={inboxProblem}
            view={inboxView}
            setView={setInboxView}
            drafts={drafts}
            setDrafts={setDrafts}
            onRefresh={() => void refresh(true)}
            onUpdated={updated}
            onSessionProblem={sessionProblem}
          />
        )}
      </div>
    );

  return (
    <div className="auth-layout">
      <aside className="identity">
        <Brand />
        <div className="premise">
          <h1>
            Keep your team
            <br />
            connected.
            <br />
            Keep your flow.
          </h1>
          <p>
            A shared place for the questions, discoveries, and decisions behind
            your code.
          </p>
          <ul>
            <li>A calmer collaboration loop</li>
            <li>Context that stays with the team</li>
            <li>Human direction, by design</li>
          </ul>
        </div>
        <small>Organizations should own their intelligence.</small>
      </aside>
      <main
        className={`auth-main${mode !== "login" && connected ? " registration-main" : ""}`}
      >
        <div className="form-wrap">
          <div className="eyebrow">YOUR TEAM, CONNECTED</div>
          <h2 ref={heading} tabIndex={-1}>
            {!connected
              ? "Connect to your workspace"
              : mode === "register"
                ? "Create your workspace"
                : mode === "join"
                  ? "Join with invite code"
                  : "Welcome back"}
          </h2>
          <p>
            {!connected
              ? "Choose the Mindmesh server your team uses."
              : mode === "register"
                ? "A shared home for your team. You will be its first administrator."
                : mode === "join"
                  ? "Use the code your administrator gave you."
                  : "Sign in to your team’s Mindmesh workspace."}
          </p>
          {error}
          {!connected ? (
            <form onSubmit={connect} aria-busy={pending}>
              <label htmlFor="serverURL">Server URL</label>
              <input
                id="serverURL"
                name="serverURL"
                type="url"
                required
                placeholder="https://mindmesh.example.com"
                value={server}
                disabled={pending}
                onChange={(e) => setServer(e.target.value)}
                aria-describedby="server-help"
                aria-invalid={!!problem?.fields?.serverURL}
              />
              <small id="server-help">
                HTTPS required. HTTP is allowed on localhost for development.
              </small>
              <button disabled={pending}>
                {pending ? "Connecting…" : "Connect to server →"}
              </button>
            </form>
          ) : (
            <>
              <div className="server-summary">
                <span>Connected to {server}</span>
                <button
                  className="text-button"
                  disabled={pending}
                  onClick={() => void changeServer()}
                >
                  Change server
                </button>
              </div>
              <AuthForm
                key={mode}
                mode={mode}
                pending={pending}
                problem={problem}
                submit={authenticate}
              />
              <div className="auth-switch">
                {(mode === "login"
                  ? ([
                      ["join", "Join with invite code"],
                      ["register", "Create a workspace"],
                    ] as const)
                  : ([["login", "Back to sign in"]] as const)
                ).map(([target, label]) => (
                  <button
                    key={target}
                    className="text-button"
                    disabled={pending}
                    onClick={() => {
                      setMode(target);
                      setProblem(undefined);
                    }}
                  >
                    {label}
                  </button>
                ))}
              </div>
              <p className="session-note">
                Your session stays in this app’s memory only.
                <br />
                You’ll sign in again after closing Mindmesh.
              </p>
            </>
          )}
        </div>
        <footer>Self-hosted · Your workspace controls access</footer>
      </main>
    </div>
  );
}
