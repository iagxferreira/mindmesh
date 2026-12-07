import { useRef, useState, type FormEvent } from 'react';
import { bridge, type Problem } from './bridge';

export default function App() {
  const [server, setServer] = useState('');
  const [connected, setConnected] = useState(false);
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const alert = useRef<HTMLDivElement>(null);
  async function connect(e: FormEvent) {
    e.preventDefault();
    setPending(true); setProblem(undefined);
    try {
      const api = bridge();
      const result = api ? await api.SetServer(server) : { problem: { code: 'BRIDGE', message: 'The desktop connection is unavailable. Open Mindmesh in the desktop app and try again.' } };
      setProblem(result.problem); setConnected(!result.problem);
      if (result.problem) requestAnimationFrame(() => alert.current?.focus());
    } catch {
      setProblem({code: 'UNAVAILABLE', message: 'Cannot connect. Check the server and try again.'});
      requestAnimationFrame(() => alert.current?.focus());
    } finally { setPending(false) }
  }
  return <div className="auth-layout">
    <aside className="identity"><div className="brand"><span aria-hidden="true">♧</span> mindmesh</div>
      <div className="premise"><h1>Keep your team<br/>connected.<br/>Keep your flow.</h1>
        <p>A shared place for the questions, discoveries, and decisions behind your code.</p>
        <ul><li>A calmer collaboration loop</li><li>Context that stays with the team</li><li>Human direction, by design</li></ul></div>
      <small>Organizations should own their intelligence.</small></aside>
    <main className="auth-main"><div className="form-wrap">
      <div className="eyebrow">YOUR TEAM, CONNECTED</div>
      <h2>Connect to your workspace</h2><p>Choose the Mindmesh server your team uses.</p>
      {problem && <div className="notice error" role="alert" tabIndex={-1} ref={alert}>{problem.message}</div>}
      <form onSubmit={connect} aria-busy={pending}>
        <label htmlFor="serverURL">Server URL</label>
        <input id="serverURL" name="serverURL" type="url" required placeholder="https://mindmesh.example.com" value={server} disabled={pending} onChange={e => {setServer(e.target.value); setConnected(false)}} aria-describedby="server-help"/>
        <small id="server-help">HTTPS required. HTTP is allowed on localhost for development.</small>
        <button disabled={pending}>{pending ? 'Connecting…' : 'Connect to server →'}</button>
      </form>
      {connected && <div role="status" className="notice">Server connected. Workspace sign-in is the next step.</div>}
    </div><footer>Self-hosted · Your workspace controls access</footer></main>
  </div>;
}
