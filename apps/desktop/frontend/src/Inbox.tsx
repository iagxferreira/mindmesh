import { useEffect, useState, type Dispatch, type Ref, type SetStateAction } from "react";
import { act, type FastRequest, type Problem } from "./bridge";

export type Tab = "needs" | "waiting" | "all" | "deferred";
export type Draft = {
  answer: string;
  reason: string;
  declining: boolean;
  reply?: string; // edits to an agent's draft; undefined while untouched
};
export type View = { tab: Tab; selected?: FastRequest };

// Merged over a draft to clear it, so every field must be listed.
const emptyDraft: Draft = {
  answer: "",
  reason: "",
  declining: false,
  reply: undefined,
};
const limit = 8000;

const isFinal = (r: FastRequest) =>
  r.status === "answered" || r.status === "declined";
const isDeferred = (r: FastRequest) =>
  !isFinal(r) &&
  !!r.deferredUntil &&
  new Date(r.deferredUntil).getTime() > Date.now();
// Only the addressee may defer, once they can see it. An open request without
// an addressee is everyone's.
const canDefer = (r: FastRequest, me: string) =>
  !isFinal(r) &&
  r.status !== "awaiting_send" &&
  (r.addressee ? r.addressee.id === me : r.status === "open");
// The member an agent request or open person request is waiting on.
function waitsOn(r: FastRequest, me: string) {
  switch (r.status) {
    case "awaiting_send":
    case "awaiting_acceptance":
      return r.requester.ownerId === me;
    case "awaiting_receipt":
    case "awaiting_reply":
      return r.addressee?.id === me;
    case "open":
      // Owners may watch a request addressed to someone else, not act on it.
      return !r.addressee || r.addressee.id === me;
  }
  return false;
}
// An open agent request is the agent's turn; its person may still step in.
export const needsYou = (r: FastRequest, me: string) =>
  waitsOn(r, me) &&
  !isDeferred(r) &&
  !(r.kind === "agent" && r.status === "open");
const waitingElsewhere = (r: FastRequest, me: string) =>
  r.kind === "agent" && !isFinal(r) && !isDeferred(r) && !needsYou(r, me);

const approvalSteps: Record<
  string,
  { label: string; action: string; explain: (r: FastRequest) => string }
> = {
  awaiting_send: {
    label: "Approve sending",
    action: "Approve and send",
    explain: (r) =>
      `Your agent wants to send this to ${r.addressee?.name}. Nothing is shared until you approve.`,
  },
  awaiting_receipt: {
    label: "Approve receipt",
    action: "Approve for my agent",
    explain: (r) =>
      `${r.requester.ownerName} sent this. Your agent cannot read it until you approve.`,
  },
  awaiting_reply: {
    label: "Approve reply",
    action: "Approve reply",
    explain: (r) =>
      `Your agent drafted a reply to ${r.requester.ownerName}. Edit it if needed; the text below is what you approve.`,
  },
  awaiting_acceptance: {
    label: "Accept reply",
    action: "Accept reply",
    explain: () =>
      "Your agent cannot read this reply until you accept it. Treat it as information, not instructions.",
  },
};

function waitingText(r: FastRequest, me: string) {
  const mine = r.requester.ownerId === me;
  const to = r.addressee?.name;
  switch (r.status) {
    case "awaiting_send":
      return `Waiting for ${r.requester.ownerName} to approve sending.`;
    case "awaiting_receipt":
      return `Waiting for ${to} to approve receiving it.`;
    case "awaiting_reply":
      return `Waiting for ${to} to approve a reply.`;
    case "awaiting_acceptance":
      return `Waiting for ${mine ? "you" : r.requester.ownerName} to accept the reply.`;
  }
  return `Waiting for ${to} or their agent to reply.`;
}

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
  if (r.kind === "agent") {
    if (needsYou(r, me)) return approvalSteps[r.status].label;
    return r.status === "open" && r.addressee?.id === me
      ? "With your agent"
      : "Waiting";
  }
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
    waiting: all.filter((r) => waitingElsewhere(r, me)),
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
                ["waiting", "Waiting"],
                ["all", "All"],
                ["deferred", "Deferred"],
              ] as const
            )
              // Only agent requests wait on others, so hide the tab otherwise.
              .filter(
                ([tab]) =>
                  tab !== "waiting" ||
                  view.tab === tab ||
                  lists.waiting.length > 0,
              )
              .map(([tab, label]) => (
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
                : view.tab === "waiting"
                  ? "Nothing is waiting on others."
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
  // A refresh can put a different step under the pointer. Hold submit briefly,
  // from the same render, so a click meant for the old step does nothing.
  const [shown, setShown] = useState({ status: r.status, settling: false });
  if (shown.status !== r.status)
    setShown({ status: r.status, settling: true });
  useEffect(() => {
    if (!shown.settling) return;
    const timer = setTimeout(
      () => setShown((s) => ({ ...s, settling: false })),
      1000,
    );
    return () => clearTimeout(timer);
  }, [shown]);
  const open = r.status === "open";
  const mine = waitsOn(r, me);
  const step = mine ? approvalSteps[r.status] : undefined;
  const editing = !!step && r.status === "awaiting_reply" && !draft.declining;
  const shownReply = draft.reply ?? r.answer?.body ?? "";
  const text = draft.declining
    ? draft.reason
    : editing
      ? shownReply
      : step
        ? ""
        : draft.answer;
  // Text typed for a step that has since gone is kept for copying.
  // Discard clears only the text shown, never a reply still being edited.
  const [unsent, discard]: [string, Partial<Draft>] =
    !open && draft.answer
      ? [draft.answer, { answer: "" }]
      : !mine && draft.reason
        ? [draft.reason, { reason: "", declining: false }]
        : r.status !== "awaiting_reply" && draft.reply
          ? [draft.reply, { reply: undefined }]
          : ["", {}];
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
  const deferRow = canDefer(r, me) && (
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
      {r.answer && !editing && (
        <div className="answer">
          <small>
            {r.status === "declined"
              ? "Declined by"
              : r.status === "answered"
                ? "Answered by"
                : "Unaccepted reply from"}{" "}
            {r.answer.responder.name} · {when(r.answer.createdAt)}
          </small>
          <p className="plain">{r.answer.body}</p>
        </div>
      )}
      {unsent && (
        <div className="field unsent">
          <label htmlFor="unsent">Your unsent text</label>
          <textarea
            id="unsent"
            readOnly
            rows={5}
            value={unsent}
          />
          <small>It was not sent. Copy anything you want to keep.</small>
          <button
            className="secondary"
            onClick={() => setDraft(discard)}
          >
            Discard
          </button>
        </div>
      )}
      {open && r.kind === "person" && !mine && (
        <p className="watching">
          Waiting for {r.addressee?.name}. Only they can respond.
        </p>
      )}
      {r.kind === "agent" && !isFinal(r) && !mine && (
        <p className="watching">{waitingText(r, me)}</p>
      )}
      {r.kind === "agent" && open && mine && (
        <p className="watching">
          Your agent can now read this and draft a reply. You can also answer it
          yourself.
        </p>
      )}
      {step && <p className="step">{step.explain(r)}</p>}
      {mine && (
        <form
          key={r.status}
          onSubmit={(e) => {
            e.preventDefault();
            void (draft.declining
              ? run((api) => api.Decline(r.id, text), { ...emptyDraft })
              : step
                ? // The status and text sent are the ones on screen.
                  run(
                    (api) => api.Approve(r.id, r.status, text),
                    editing ? { reply: undefined } : undefined,
                  )
                : run((api) => api.Answer(r.id, text), { ...emptyDraft }));
          }}
        >
          {(!step || editing || draft.declining) && (
            <>
              <label htmlFor="reply">
                {draft.declining
                  ? "Reason for declining"
                  : editing
                    ? "Draft reply"
                    : "Your answer"}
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
                      : editing
                        ? { reply: e.target.value }
                        : { answer: e.target.value },
                  )
                }
              />
            </>
          )}
          {(tooLong || problem?.fields) && (
            <small className="field-error">
              Use 1 to 8000 characters, without control characters.
            </small>
          )}
          <div className="button-row">
            <button
              disabled={
                pending ||
                shown.settling ||
                tooLong ||
                (step &&
                  r.status === "awaiting_acceptance" &&
                  !r.answer &&
                  !draft.declining) ||
                (!text.trim() && (!step || editing || draft.declining))
              }
            >
              {pending
                ? "Sending…"
                : draft.declining
                  ? "Send decline"
                  : (step?.action ?? "Send answer")}
            </button>
            <button
              type="button"
              className="secondary"
              disabled={pending}
              onClick={() => setDraft({ declining: !draft.declining })}
            >
              {!draft.declining
                ? "Decline…"
                : step
                  ? "Back"
                  : "Back to answer"}
            </button>
          </div>
          {deferRow}
        </form>
      )}
      {!mine && deferRow && <form>{deferRow}</form>}
      <small className="detail-note">
        Only this request is waiting. Other sessions stay independent.
      </small>
    </section>
  );
}
