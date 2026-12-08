import { useRef, type FormEvent } from "react";
import type { Problem } from "./bridge";
import type { api } from "../wailsjs/go/models";

export type Mode = "login" | "register" | "join";
export type AuthInput = api.RegisterRequest & { code: string };

const labels: Record<Mode, [string, string]> = {
  login: ["Sign in →", "Signing in…"],
  register: ["Create workspace →", "Creating workspace…"],
  join: ["Join workspace →", "Joining…"],
};

export default function AuthForm({
  pending,
  problem,
  submit,
  mode,
}: {
  pending: boolean;
  problem?: Problem;
  mode: Mode;
  submit: (input: AuthInput) => Promise<void>;
}) {
  const form = useRef<HTMLFormElement>(null);
  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    const input = Object.fromEntries(data.entries()) as unknown as AuthInput;
    // No password in React state/storage. Clear even when validation or network fails.
    const password = form.current?.elements.namedItem(
      "password",
    ) as HTMLInputElement;
    password.value = "";
    await submit(input);
    input.password = "";
  }
  const creating = mode !== "login";
  const fields = [
    ...(mode === "register"
      ? [["tenantName", "Workspace name", "text", "organization"]]
      : []),
    ["tenantSlug", "Workspace slug", "text", "off"],
    ...(mode === "join" ? [["code", "Invite code", "text", "off"]] : []),
    ...(creating ? [["name", "Your name", "text", "name"]] : []),
    ...(mode !== "join" ? [["email", "Email address", "email", "email"]] : []),
    [
      "password",
      "Password",
      "password",
      creating ? "new-password" : "current-password",
    ],
  ];
  const hints: Record<string, string> = {
    tenantSlug: "3–63 lowercase letters, digits, or single hyphens.",
    code: "Starts with mmi_. Your email comes from the invitation.",
    password: creating
      ? "Use at least 12 characters. Your password is not saved on this device."
      : "Your password is not saved on this device.",
  };
  return (
    <form ref={form} onSubmit={onSubmit} aria-busy={pending}>
      {fields.map(([name, label, type, autoComplete]) => (
        <div className="field" key={name}>
          <label htmlFor={name}>{label}</label>
          <input
            id={name}
            name={name}
            type={type}
            autoComplete={autoComplete}
            spellCheck={name === "code" ? false : undefined}
            required
            disabled={pending}
            maxLength={name === "tenantSlug" ? 63 : undefined}
            pattern={
              name === "tenantSlug" ? "[a-z0-9]+(-[a-z0-9]+)*" : undefined
            }
            minLength={
              name === "tenantSlug"
                ? 3
                : name === "password" && creating
                  ? 12
                  : undefined
            }
            aria-invalid={!!problem?.fields?.[name]}
            aria-describedby={
              problem?.fields?.[name]
                ? `${name}-error`
                : hints[name]
                  ? `${name}-hint`
                  : undefined
            }
          />
          {hints[name] && !problem?.fields?.[name] && (
            <small id={`${name}-hint`}>{hints[name]}</small>
          )}
          {problem?.fields?.[name] && (
            <small className="field-error" id={`${name}-error`}>
              {problem.fields[name]}
            </small>
          )}
        </div>
      ))}
      <button disabled={pending}>{labels[mode][pending ? 1 : 0]}</button>
    </form>
  );
}
