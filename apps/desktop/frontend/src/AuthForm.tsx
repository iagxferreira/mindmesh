import { useRef, type FormEvent } from "react";
import type { Problem } from "./bridge";
import type { api } from "../wailsjs/go/models";

export default function AuthForm({
  pending,
  problem,
  submit,
  register,
}: {
  pending: boolean;
  problem?: Problem;
  register: boolean;
  submit: (input: api.RegisterRequest) => Promise<void>;
}) {
  const form = useRef<HTMLFormElement>(null);
  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    const input = Object.fromEntries(
      data.entries(),
    ) as unknown as api.RegisterRequest;
    // No password in React state/storage. Clear even when validation or network fails.
    const password = form.current?.elements.namedItem(
      "password",
    ) as HTMLInputElement;
    password.value = "";
    await submit(input);
    input.password = "";
  }
  const fields = [
    ...(register
      ? [["tenantName", "Workspace name", "text", "organization"]]
      : []),
    ["tenantSlug", "Workspace slug", "text", "off"],
    ...(register ? [["name", "Your name", "text", "name"]] : []),
    ["email", "Email address", "email", "email"],
    [
      "password",
      "Password",
      "password",
      register ? "new-password" : "current-password",
    ],
  ];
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
            required
            disabled={pending}
            maxLength={name === "tenantSlug" ? 63 : undefined}
            pattern={
              name === "tenantSlug" ? "[a-z0-9]+(-[a-z0-9]+)*" : undefined
            }
            minLength={
              name === "tenantSlug"
                ? 3
                : name === "password" && register
                  ? 12
                  : undefined
            }
            aria-invalid={!!problem?.fields?.[name]}
            aria-describedby={
              problem?.fields?.[name]
                ? `${name}-error`
                : name === "password" || name === "tenantSlug"
                  ? `${name}-hint`
                  : undefined
            }
          />
          {name === "password" && !problem?.fields?.[name] && (
            <small id="password-hint">
              {register
                ? "Use at least 12 characters. Your password is not saved on this device."
                : "Your password is not saved on this device."}
            </small>
          )}
          {name === "tenantSlug" && !problem?.fields?.[name] && (
            <small id="tenantSlug-hint">
              3–63 lowercase letters, digits, or single hyphens.
            </small>
          )}
          {problem?.fields?.[name] && (
            <small className="field-error" id={`${name}-error`}>
              {problem.fields[name]}
            </small>
          )}
        </div>
      ))}
      <button disabled={pending}>
        {pending
          ? register
            ? "Creating workspace…"
            : "Signing in…"
          : register
            ? "Create workspace →"
            : "Sign in →"}
      </button>
    </form>
  );
}
