import { useEffect, useRef, useState, type FormEvent, type Ref } from "react";
import { act, type Problem, type Session } from "./bridge";
import Brand from "./Brand";

export default function ChangePassword({
  session,
  heading,
  onChanged,
  onSessionProblem,
  onSignOut,
}: {
  session: Session;
  heading: Ref<HTMLHeadingElement>;
  onChanged: (session: Session) => void;
  onSessionProblem: (problem: Problem) => void;
  onSignOut: () => void;
}) {
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const alert = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (problem) alert.current?.focus();
  }, [problem]);

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = e.currentTarget;
    const data = new FormData(form);
    const currentPassword = String(data.get("currentPassword"));
    const newPassword = String(data.get("newPassword"));
    const confirmation = String(data.get("confirmation"));
    form.reset();
    if (newPassword !== confirmation || newPassword === currentPassword) {
      setProblem({
        code: "VALIDATION_ERROR",
        message:
          newPassword !== confirmation
            ? "The new passwords do not match."
            : "Choose a password that differs from the temporary one.",
      });
      return;
    }
    setPending(true);
    setProblem(undefined);
    const result = await act((api) =>
      api.ChangePassword({ currentPassword, newPassword }),
    );
    setPending(false);
    if (result.problem?.code === "UNAUTHENTICATED")
      onSessionProblem(result.problem);
    else if (result.problem)
      setProblem(
        result.problem.code === "INVALID_CREDENTIALS"
          ? {
              ...result.problem,
              message: "Your current password is incorrect.",
            }
          : result.problem,
      );
    else if (result.session && !result.session.mustChangePassword)
      onChanged(result.session);
    else
      setProblem({
        code: "UNEXPECTED_RESPONSE",
        message:
          "The change could not be verified. Sign out and sign in again.",
      });
  }

  return (
    <div className="auth-layout">
      <aside className="identity">
        <Brand />
        <small>Organizations should own their intelligence.</small>
      </aside>
      <main className="auth-main">
        <div className="form-wrap">
          <div className="eyebrow">ONE STEP BEFORE YOU START</div>
          <h2 ref={heading} tabIndex={-1}>
            Choose your own password
          </h2>
          <p>
            Your administrator set a temporary password for {session.user.email}
            .
          </p>
          {problem && (
            <div
              className="notice error"
              role="alert"
              tabIndex={-1}
              ref={alert}
            >
              {problem.message}
            </div>
          )}
          <form onSubmit={submit} aria-busy={pending}>
            {[
              ["currentPassword", "Temporary password", "current-password"],
              ["newPassword", "New password", "new-password"],
              ["confirmation", "Repeat new password", "new-password"],
            ].map(([name, label, autoComplete]) => (
              <div className="field" key={name}>
                <label htmlFor={name}>{label}</label>
                <input
                  id={name}
                  name={name}
                  type="password"
                  autoComplete={autoComplete}
                  required
                  minLength={name === "currentPassword" ? undefined : 12}
                  disabled={pending}
                  aria-invalid={!!problem?.fields?.[name]}
                />
                {name === "newPassword" && (
                  <small>
                    {problem?.fields?.newPassword ||
                      "Use at least 12 characters."}
                  </small>
                )}
              </div>
            ))}
            <button disabled={pending}>
              {pending ? "Saving…" : "Set password and continue →"}
            </button>
          </form>
          <div className="auth-switch">
            <button
              className="text-button"
              disabled={pending}
              onClick={onSignOut}
            >
              Sign out
            </button>
          </div>
        </div>
        <footer>Self-hosted · Your workspace controls access</footer>
      </main>
    </div>
  );
}
