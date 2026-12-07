import { useState, type Dispatch, type Ref, type SetStateAction } from "react";
import { act, type FastRequest, type Problem } from "./bridge";

export type Tab = "needs" | "all" | "deferred";
export type Draft = { answer: string; reason: string; declining: boolean };
export type View = { tab: Tab; selected?: FastRequest };

const emptyDraft: Draft = { answer: "", reason: "", declining: false };
const limit = 8000;

const isDeferred = (r: FastRequest) =>
  r.status === "open" &&
  !!r.deferredUntil &&
  new Date(r.deferredUntil).getTime() > Date.now();
// Owners may watch a request addressed to someone else, but not act on it.
const mayAct = (r: FastRequest, me: string) =>
  r.status === "open" && (!r.addressee || r.addressee.id === me);
export const needsYou = (r: FastRequest, me: string) =>
  mayAct(r, me) && !isDeferred(r);

function ago(value: string) {
  const minutes = Math.floor((Date.now() - new Date(value).getTime()) / 60000);
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes} min ago`;
  if (minutes < 1440) return `${Math.floor(minutes / 60)} h ago`;
  return `${Math.floor(minutes / 1440)} d ago`;
}
const when = (value: string) =>
  new Date(value).toLocaleString("en", {
    dateStyle: "medium",
    timeStyle: "short",
  });
function kind(r: FastRequest, me: string) {
  if (r.status === "answered") return "Answered";
  if (r.status === "declined") return "Declined";
  if (isDeferred(r)) return "Deferred";
  if (!r.addressee) return "Workspace";
  return r.addressee.id === me ? "For you" : `For ${r.addressee.name}`;
}

export default function Inbox({
  requests,
  me,
  workspace,
  footer,
  heading,
  loading,
  problem,
  view,
  setView,
  drafts,
  setDrafts,
  onRefresh,
  onUpdated,
  onSessionProblem,
}: {
  requests?: FastRequest[];
  me: string;
  workspace: string;
  footer: string;
  heading: Ref<HTMLHeadingElement>;
  loading: boolean;
  problem?: Problem;
  view: View;
  setView: Dispatch<SetStateAction<View>>;
  drafts: Record<string, Draft>;
  setDrafts: Dispatch<SetStateAction<Record<string, Draft>>>;
  onRefresh: () => void;
  onUpdated: (request: FastRequest) => void;
  onSessionProblem: (problem: Problem) => void;
}) {
  const all = requests ?? [];
  const lists: Record<Tab, FastRequest[]> = {
    needs: all.filter((r) => needsYou(r, me)),
    all,
    deferred: all.filter(isDeferred),
  };
  const list = lists[view.tab];
  const selected = view.selected;

  return (
    <main className="inbox-main fast-track">
      <header className="inbox-header">
        <div>
          <h1 ref={heading} tabIndex={-1}>
            Fast Track
          </h1>
          <p>Keep your team moving. Keep your flow.</p>
        </div>
        <button className="secondary" disabled={loading} onClick={onRefresh}>
          {loading ? "Checking…" : "Refresh inbox"}
        </button>
      </header>
      {problem && (
        <div className="notice error inbox-problem" role="alert">
          {problem.message}
          {requests && " Showing the last loaded requests."}
        </div>
      )}
      <div className="split">
        <section className="queue" aria-label="Requests">
          <div className="tabs">
            {(
              [
                ["needs", "Needs you"],
                ["all", "All"],
                ["deferred", "Deferred"],
              ] as const
            ).map(([tab, label]) => (
              <button
                key={tab}
                className="tab"
                aria-pressed={view.tab === tab}
                onClick={() => setView((v) => ({ ...v, tab }))}
              >
                {label} <span>{lists[tab].length}</span>
              </button>
            ))}
          </div>
          <ul>
            {list.map((r) => (
              <li key={r.id}>
                <button
                  className="queue-item"
                  aria-current={selected?.id === r.id ? "true" : undefined}
                  onClick={() => setView((v) => ({ ...v, selected: r }))}
                >
                  <span className="queue-meta">
                    <span>{kind(r, me)}</span>
                    <span>{ago(r.createdAt)}</span>
                  </span>
                  <strong>{r.title}</strong>
                  <small>
                    {r.requester.ownerName} · {r.requester.agentName}
                  </small>
                </button>
              </li>
            ))}
          </ul>
          {requests && list.length === 0 && (
            <p className="queue-empty">
              {view.tab === "needs"
                ? "Nothing needs you."
                : view.tab === "deferred"
                  ? "Nothing deferred."
                  : "No requests yet."}
            </p>
          )}
        </section>
        {selected ? (
          <Detail
            key={selected.id}
            request={selected}
            me={me}
            draft={drafts[selected.id] ?? emptyDraft}
            setDraft={(change) =>
              setDrafts((all) => ({
                ...all,
                [selected.id]: {
                  ...(all[selected.id] ?? emptyDraft),
                  ...change,
                },
              }))
            }
            onUpdated={onUpdated}
            onSessionProblem={onSessionProblem}
          />
        ) : (
          <section className="detail detail-empty">
            {!requests ? (
              <p>{problem ? "Requests could not be loaded." : "Loading…"}</p>
            ) : all.length === 0 ? (
              <>
                <h2>Your inbox is clear</h2>
                <p>No requests in {workspace}.</p>
              </>
            ) : (
              <p>Select a request.</p>
            )}
          </section>
        )}
      </div>
      <footer className="inbox-footer">{footer}</footer>
    </main>
  );
}

// All agent-written values are rendered as React text, never as markup.
function Detail({
  request: r,
  me,
  draft,
  setDraft,
  onUpdated,
  onSessionProblem,
}: {
  request: FastRequest;
  me: string;
  draft: Draft;
  setDraft: (change: Partial<Draft>) => void;
  onUpdated: (request: FastRequest) => void;
  onSessionProblem: (problem: Problem) => void;
}) {
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const open = r.status === "open";
  const text = draft.declining ? draft.reason : draft.answer;
  const tooLong = [...text.trim()].length > limit;

  async function run(
    action: Parameters<
      typeof act<{ problem?: Problem; request?: FastRequest }>
    >[0],
    sent?: Partial<Draft>,
  ) {
    setPending(true);
    setProblem(undefined);
    const result = await act(action);
    setPending(false);
    // Clear only what the server accepted; any failure keeps the typed text.
    if (!result.problem && sent) setDraft(sent);
    if (result.request) onUpdated(result.request);
    if (result.problem) {
      setProblem(result.problem);
      onSessionProblem(result.problem);
    }
  }
  const defer = (hours: number) =>
    run((api) =>
      api.Defer(
        r.id,
        hours ? new Date(Date.now() + hours * 3600000).toISOString() : "",
      ),
    );

  return (
    <section className="detail" aria-labelledby="request-title">
      <div className="queue-meta">
        <span className="pill">{kind(r, me)}</span>
        <span>{ago(r.createdAt)}</span>
      </div>
      <h2 id="request-title">{r.title}</h2>
      <p className="requester">
        <strong>{r.requester.agentName}</strong> · on behalf of{" "}
        {r.requester.ownerName}
      </p>
      <p className="plain">{r.body}</p>
      {problem && (
        <div className="notice error" role="alert">
          {problem.message}
        </div>
      )}
      {r.answer && (
        <div className="answer">
          <small>
            {r.status === "declined" ? "Declined by" : "Answered by"}{" "}
            {r.answer.responder.name} · {when(r.answer.createdAt)}
          </small>
          <p className="plain">{r.answer.body}</p>
        </div>
      )}
      {!open && (draft.answer || draft.reason) && (
        <div className="field unsent">
          <label htmlFor="unsent">Your unsent text</label>
          <textarea
            id="unsent"
            readOnly
            rows={5}
            value={draft.answer || draft.reason}
          />
          <small>It was not sent. Copy anything you want to keep.</small>
          <button
            className="secondary"
            onClick={() => setDraft({ ...emptyDraft })}
          >
            Discard
          </button>
        </div>
      )}
      {open && !mayAct(r, me) && (
        <p className="watching">
          Waiting for {r.addressee?.name}. Only they can respond.
        </p>
      )}
      {mayAct(r, me) && (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void (draft.declining
              ? run((api) => api.Decline(r.id, text), {
                  reason: "",
                  answer: "",
                  declining: false,
                })
              : run((api) => api.Answer(r.id, text), { ...emptyDraft }));
          }}
        >
          <label htmlFor="reply">
            {draft.declining ? "Reason for declining" : "Your answer"}
          </label>
          <textarea
            id="reply"
            rows={6}
            value={text}
            readOnly={pending}
            aria-invalid={tooLong || !!problem?.fields}
            onChange={(e) =>
              setDraft(
                draft.declining
                  ? { reason: e.target.value }
                  : { answer: e.target.value },
              )
            }
          />
          {(tooLong || problem?.fields) && (
            <small className="field-error">
              Use 1 to 8000 characters, without control characters.
            </small>
          )}
          <div className="button-row">
            <button disabled={pending || !text.trim() || tooLong}>
              {pending
                ? "Sending…"
                : draft.declining
                  ? "Send decline"
                  : "Send answer"}
            </button>
            <button
              type="button"
              className="secondary"
              disabled={pending}
              onClick={() => setDraft({ declining: !draft.declining })}
            >
              {draft.declining ? "Back to answer" : "Decline…"}
            </button>
          </div>
          <div className="button-row defer-row">
            {isDeferred(r) ? (
              <>
                <span>Deferred until {when(r.deferredUntil!)}</span>
                <button
                  type="button"
                  className="secondary"
                  disabled={pending}
                  onClick={() => void defer(0)}
                >
                  Resume now
                </button>
              </>
            ) : (
              <>
                <span>Defer for</span>
                {(
                  [
                    [1, "1 hour"],
                    [24, "1 day"],
                    [168, "1 week"],
                  ] as const
                ).map(([hours, label]) => (
                  <button
                    key={hours}
                    type="button"
                    className="secondary"
                    disabled={pending}
                    onClick={() => void defer(hours)}
                  >
                    {label}
                  </button>
                ))}
              </>
            )}
          </div>
        </form>
      )}
      <small className="detail-note">
        Only this request is waiting. Other sessions stay independent.
      </small>
    </section>
  );
}
