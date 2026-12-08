import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
  type Ref,
} from "react";
import { act, type Invitation, type Member, type Problem } from "./bridge";

// Prefer the Wails clipboard; WebKit may refuse the browser API.
async function copyText(text: string) {
  const native = (
    window as {
      runtime?: { ClipboardSetText?: (t: string) => Promise<boolean> };
    }
  ).runtime?.ClipboardSetText;
  if (native) return native(text);
  await navigator.clipboard.writeText(text);
  return true;
}

export default function Members({
  heading,
  onSessionProblem,
}: {
  heading: Ref<HTMLHeadingElement>;
  onSessionProblem: (problem: Problem) => void;
}) {
  const [members, setMembers] = useState<Member[]>();
  const [invitations, setInvitations] = useState<Invitation[]>([]);
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [notice, setNotice] = useState("");
  // The code lives only in this component's memory, until dismissed or left.
  const [invite, setInvite] = useState<{
    id: string;
    email: string;
    code: string;
  }>();
  const [copied, setCopied] = useState("");
  const alert = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (problem) alert.current?.focus();
  }, [problem]);

  const report = useCallback(
    (found?: Problem) => {
      setProblem(found);
      if (found) onSessionProblem(found);
    },
    [onSessionProblem],
  );

  const load = useCallback(async () => {
    const team = await act((api) => api.Team());
    if (team.problem) return report(team.problem);
    setMembers(team.members ?? []);
    setInvitations(team.invitations ?? []);
  }, [report]);
  useEffect(() => {
    void load();
  }, [load]);

  async function run(action: () => Promise<{ problem?: Problem } | void>) {
    setPending(true);
    setProblem(undefined);
    setNotice("");
    const result = await action();
    if (result?.problem) report(result.problem);
    else await load();
    setPending(false);
  }

  async function addAccount(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = e.currentTarget;
    const data = new FormData(form);
    const input = {
      name: String(data.get("name")),
      email: String(data.get("email")),
      temporaryPassword: String(data.get("temporaryPassword")),
    };
    (form.elements.namedItem("temporaryPassword") as HTMLInputElement).value =
      "";
    await run(async () => {
      const result = await act((api) => api.CreateMember(input));
      if (!result.problem) {
        form.reset();
        setNotice(
          `Account created for ${input.email}. Share the temporary password yourself; they must change it when they first sign in.`,
        );
      }
      return result;
    });
  }

  async function createInvite(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = e.currentTarget;
    const email = String(new FormData(form).get("inviteEmail"));
    setInvite(undefined);
    setCopied("");
    await run(async () => {
      const result = await act((api) => api.CreateInvitation({ email }));
      if (!result.problem && result.code && result.id) {
        form.reset();
        setInvite({
          id: result.id,
          email: result.email ?? email,
          code: result.code,
        });
      }
      return result;
    });
  }

  async function revoke(invitation: Invitation) {
    await run(async () => {
      const result = await act((api) => api.RevokeInvitation(invitation.id));
      if (!result.problem) {
        if (invite?.id === invitation.id) setInvite(undefined);
        setNotice(`Invitation for ${invitation.email} revoked.`);
      }
      return result;
    });
  }

  const field = (name: string, label: string, type: string) => (
    <div className="field">
      <label htmlFor={name}>{label}</label>
      <input
        id={name}
        name={name}
        type={type}
        autoComplete={type === "password" ? "new-password" : "off"}
        required
        minLength={type === "password" ? 12 : undefined}
        disabled={pending}
        aria-invalid={!!problem?.fields?.[name]}
      />
      {type === "password" && (
        <small>
          {problem?.fields?.[name] || "Use at least 12 characters."}
        </small>
      )}
    </div>
  );

  return (
    <main className="inbox-main">
      <header className="inbox-header">
        <div>
          <h1 ref={heading} tabIndex={-1}>
            Members
          </h1>
          <p>Who can see and answer in this workspace.</p>
        </div>
        <button
          className="secondary"
          disabled={pending}
          onClick={() => void run(async () => {})}
        >
          Refresh
        </button>
      </header>
      <div className="members-body">
        {problem && (
          <div className="notice error" role="alert" tabIndex={-1} ref={alert}>
            {problem.message}
          </div>
        )}
        {notice && (
          <div className="notice" role="status">
            {notice}
          </div>
        )}
        <div className="members-columns">
          <div>
            <section aria-labelledby="people-title">
              <h2 id="people-title">People</h2>
              {!members ? (
                <p>{problem ? "Not loaded." : "Loading…"}</p>
              ) : (
                <ul className="rows">
                  {members.map((m) => (
                    <li key={m.id}>
                      <div>
                        <strong>{m.name}</strong>
                        <small>{m.email}</small>
                      </div>
                      <span className="pill">
                        {m.role === "admin" ? "Admin" : "Member"}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </section>
            <section aria-labelledby="pending-title">
              <h2 id="pending-title">Pending invitations</h2>
              {invitations.length === 0 ? (
                <p>None.</p>
              ) : (
                <ul className="rows">
                  {invitations.map((i) => (
                    <li key={i.id}>
                      <div>
                        <strong>{i.email}</strong>
                        <small>
                          Expires{" "}
                          {new Date(i.expiresAt).toLocaleDateString("en", {
                            dateStyle: "medium",
                          })}
                        </small>
                      </div>
                      <button
                        className="secondary"
                        disabled={pending}
                        aria-label={`Revoke invitation for ${i.email}`}
                        onClick={() => void revoke(i)}
                      >
                        Revoke
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </section>
          </div>
          <div>
            <section aria-labelledby="invite-title">
              <h2 id="invite-title">Invite someone</h2>
              <p>
                They choose their own password. Mindmesh does not send email.
              </p>
              <form onSubmit={createInvite}>
                {field("inviteEmail", "Invitee email", "email")}
                <button disabled={pending}>Create invite code</button>
              </form>
              {invite && (
                <div className="invite-code" role="status">
                  <strong>Invite code for {invite.email}</strong>
                  <code>{invite.code}</code>
                  <small>
                    Shown only once. It works one time and expires in 7 days.
                  </small>
                  <div className="button-row">
                    <button
                      onClick={() =>
                        void copyText(invite.code)
                          .then((ok) => {
                            if (!ok) throw new Error("refused");
                            setCopied("Copied.");
                          })
                          .catch(() =>
                            setCopied(
                              "Copy failed. Select the code and copy it.",
                            ),
                          )
                      }
                    >
                      Copy code
                    </button>
                    <button
                      className="secondary"
                      onClick={() => setInvite(undefined)}
                    >
                      Done
                    </button>
                    <span aria-live="polite">{copied}</span>
                  </div>
                </div>
              )}
            </section>
            <section aria-labelledby="account-title">
              <h2 id="account-title">Add an account</h2>
              <p>You set a temporary password and share it with them.</p>
              <form onSubmit={addAccount}>
                {field("name", "Name", "text")}
                {field("email", "Account email", "email")}
                {field("temporaryPassword", "Temporary password", "password")}
                <button disabled={pending}>Add account</button>
              </form>
            </section>
          </div>
        </div>
      </div>
    </main>
  );
}
