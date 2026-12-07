// This is the desktop action seam, not a second HTTP protocol.
import type { main, api } from "../wailsjs/go/models";
import type * as Actions from "../wailsjs/go/main/App";
export type Problem = main.Problem;
export type Session = Pick<api.Session, "user" | "tenant" | "expiresAt">;
export type Result = { problem?: main.Result["problem"]; session?: Session };
export type Bridge = {
  SetServer: (...args: Parameters<typeof Actions.SetServer>) => Promise<Result>;
  Register: (...args: Parameters<typeof Actions.Register>) => Promise<Result>;
  Login: (...args: Parameters<typeof Actions.Login>) => Promise<Result>;
  Session: () => Promise<Result>;
  Inbox: () => Promise<Result>;
  Logout: () => Promise<Result>;
};
declare global {
  interface Window {
    go?: { main?: { App?: Bridge } };
  }
}
export function bridge(): Bridge | undefined {
  return window.go?.main?.App;
}
