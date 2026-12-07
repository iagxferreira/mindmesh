// This is the desktop action seam, not a second HTTP protocol.
import type { main } from '../wailsjs/go/models';
import type * as Actions from '../wailsjs/go/main/App';
export type Problem = main.Problem;
export type Result = Pick<main.Result, 'problem'>;
export type Bridge = { SetServer: (...args: Parameters<typeof Actions.SetServer>) => Promise<Result> };
declare global {
  interface Window { go?: { main?: { App?: Bridge } } }
}
export function bridge(): Bridge | undefined { return window.go?.main?.App }
