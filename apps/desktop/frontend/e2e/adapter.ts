// TEST-ONLY: imported exclusively in Vite test mode. Never authenticates production.
import type { Bridge } from '../src/bridge';
declare global { interface Window { __fixture?: { error?: string; delay?: number; missing?: boolean } } }
if (!window.__fixture?.missing) {
  const adapter: Bridge = {
    async SetServer() {
      await new Promise(resolve => setTimeout(resolve, window.__fixture?.delay || 0));
      return window.__fixture?.error ? {problem:{code:'UNAVAILABLE',message:'Cannot reach this server. Check the address and connection, then retry.'}} : {};
    },
  };
  window.go = {main:{App:adapter}};
}
