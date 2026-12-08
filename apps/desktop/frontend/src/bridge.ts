// This is the desktop action seam, not a second HTTP protocol.
import type { main, api } from "../wailsjs/go/models";
import type * as Actions from "../wailsjs/go/main/App";
export type Problem = main.Problem;
export type Session = Pick<
  api.Session,
  "user" | "tenant" | "expiresAt" | "mustChangePassword"
>;
export type Member = Pick<api.Member, "id" | "name" | "email" | "role">;
export type Invitation = { id: string; email: string; expiresAt: string };
export type FastRequest = {
  id: string;
  kind: string;
  status: string;
  title: string;
  body: string;
  requester: api.Requester;
  addressee?: api.Person | null;
  answer?: {
    body: string;
    responder: api.Person;
    createdAt: string;
  } | null;
  deferredUntil?: string | null;
  createdAt: string;
};
export type InboxResult = Result & { requests?: FastRequest[] | null };
export type RequestResult = { problem?: Problem; request?: FastRequest };
export type TeamResult = {
  problem?: Problem;
  members?: Member[];
  invitations?: Invitation[];
};
export type InviteResult = {
  problem?: Problem;
  id?: string;
  email?: string;
  code?: string;
};
export type Result = { problem?: main.Result["problem"]; session?: Session };
export type Bridge = {
  SetServer: (...args: Parameters<typeof Actions.SetServer>) => Promise<Result>;
  Register: (...args: Parameters<typeof Actions.Register>) => Promise<Result>;
  Login: (...args: Parameters<typeof Actions.Login>) => Promise<Result>;
  Session: () => Promise<Result>;
  Inbox: () => Promise<InboxResult>;
  Answer: (id: string, body: string) => Promise<RequestResult>;
  Decline: (id: string, reason: string) => Promise<RequestResult>;
  Defer: (id: string, until: string) => Promise<RequestResult>;
  Approve: (
    id: string,
    expectedStatus: string,
    body: string,
  ) => Promise<RequestResult>;
  Logout: () => Promise<Result>;
  Join: (...args: Parameters<typeof Actions.Join>) => Promise<Result>;
  ChangePassword: (
    ...args: Parameters<typeof Actions.ChangePassword>
  ) => Promise<Result>;
  Team: () => Promise<TeamResult>;
  CreateMember: (
    ...args: Parameters<typeof Actions.CreateMember>
  ) => Promise<Result>;
  CreateInvitation: (
    ...args: Parameters<typeof Actions.CreateInvitation>
  ) => Promise<InviteResult>;
  RevokeInvitation: (id: string) => Promise<Result>;
};
declare global {
  interface Window {
    go?: { main?: { App?: Bridge } };
  }
}
export const unavailable: Problem = {
  code: "UNAVAILABLE",
  message:
    "Cannot complete the request. Check the server connection and try again.",
};
export const missing: Problem = {
  code: "BRIDGE",
  message:
    "The desktop connection is unavailable. Open Mindmesh in the desktop app and try again.",
};

// Every action resolves to a result; a missing or failing bridge is a problem.
export async function act<T extends { problem?: Problem }>(
  action: (api: Bridge) => Promise<T>,
): Promise<T> {
  const api = bridge();
  try {
    if (api) return await action(api);
    return { problem: { ...missing } } as T;
  } catch {
    return { problem: { ...unavailable } } as T;
  }
}

export function bridge(): Bridge | undefined {
  return window.go?.main?.App;
}
