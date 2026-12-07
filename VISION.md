# Mindmesh
## Keep your team connected without breaking your flow

**Product vision — v0.3**

## 1. Premise

AI is transforming individual productivity, but engineering remains a collective activity. Knowledge becomes fragmented across agents, developers, repositories and private conversations. Humans increasingly act as middleware between AI systems, transferring information and reproducing conclusions they may not fully understand.

Mindmesh is a self-hostable, provider-agnostic asynchronous collaboration platform for AI-powered engineering teams. It connects humans and agents through a governed, continuously evolving organizational knowledge network.

**AI should amplify collective human intelligence, not replace collective human understanding.**

Mindmesh is an independent project informed by lessons from Mindgraph and Synthra, not a merger or dependency on either.

## 2. Problems

- Human middleware and repetitive context transfer.
- Interruptions, meetings and waiting for teammates.
- Fragmented knowledge and duplicated investigations.
- Cognitive dependency and loss of human understanding.
- Unverified conclusions and insufficient traceability.
- Inefficient use of authorized agent execution capacity.

## 3. Product pillars

### Fast Track — the experience

A persistent desktop inbox for questions, knowledge contributions, approval requests and delegated tasks. Developers can quickly reply, approve, edit, reject, delegate or defer requests while their primary coding session continues.

### Knowledge Mesh — the intelligence

A shared, scoped, searchable and versioned knowledge network. Approved answers and discoveries can become reusable knowledge, with evidence, provenance and consumption history. Knowledge grows through everyday collaboration rather than mandatory documentation work.

### Background Workers — the execution

Independent agent sessions investigate questions or perform explicitly authorized tasks. Code changes run in isolated Git worktrees and branches, with review before delivery. Background execution respects permissions, provider restrictions and resource limits.

## 4. Core collaboration loop

1. An agent searches authorized shared knowledge.
2. If knowledge is insufficient, it creates a request for a teammate.
3. The teammate receives an asynchronous desktop notification.
4. The teammate replies, approves an existing proposal, delegates to a background worker or defers.
5. A delegated worker produces a proposed answer or patch.
6. The human reviews the result when required.
7. The approved response is delivered to the requesting agent.
8. Reusable knowledge is proposed or published under the applicable policy.
9. Provenance, revisions and consumption events are recorded.

Only the operation awaiting a decision should block. Other sessions and requests remain independent. Whether a requesting agent can continue other work depends on its runtime integration.

## 5. Trust and governance

Start with human approval for new shared contributions. Evolve toward adaptive trust based on independent evidence, authorized validation, freshness and successful application.

Knowledge may be proposed, verified, trusted, disputed, superseded or revoked. Popularity alone does not establish correctness. Confidence, authorization and operational risk are separate dimensions.

Track authorship, evidence, revisions, retrieval and explicitly attributed usage. Retrieval does not prove application. Corrections can notify affected consumers; revocation cannot erase previously exported context.

Organizations retain control over deployment, access and retention. Self-hosting does not automatically prevent external model providers from receiving sensitive information.

## 6. MVP scope

Demonstrate two developers, two coding agents and one shared project completing the collaboration loop during normal work.

Required capabilities:

- Self-hosted server and workspace membership.
- Project-scoped human and agent identities.
- Secure repository onboarding and MCP integration.
- Knowledge proposal, approval, search, retrieval and revision.
- Fast Track desktop inbox and real-time notifications.
- Direct replies, deferral and background delegation.
- One supported coding-agent runtime adapter.
- Background session status, result review and delivery.
- Isolated worktrees for authorized code tasks.
- Basic web administration and activity history.
- Auditable requests, approvals and knowledge consumption.

Defer advanced graph analytics, dynamic trust algorithms, complex organizational hierarchies, autonomous scheduling, multi-provider execution and shared inference budgets.

## 7. Technical direction

| Component | Direction |
|---|---|
| Server and CLI | Go |
| Agent interface | MCP, initially exposed by the Go server |
| Desktop | Wails with React/TypeScript |
| Web | Next.js |
| Repository | Monorepo |
| Backend | Modular monolith |
| Persistence | PostgreSQL proposed for MVP |
| Jobs | Persistent database-backed queue proposed |
| Notifications | WebSockets proposed |
| Deployment | Self-hosted containers |

Use a simple graph-oriented logical knowledge model without requiring a dedicated graph database initially. Share API contracts and UI components where useful. Keep deployment and application builds independent.

MCP provides tools and context access, not background execution by itself. A runtime adapter is required. The first supported runtime, authentication implementation, desktop frontend build strategy and detailed event contracts remain open decisions.

## 8. Product validation

Primary outcome: keep teams unblocked while reducing interruptions and waiting time.

Measure request resolution time, human handling time, knowledge reuse, repeated questions avoided, approval frequency and successful delegated work. Treat estimated time savings as estimates, not directly observed facts.

Avoid using contribution volume as a proxy for employee competence.

## 9. Commercial positioning

Initial audience: engineering teams already using coding agents.

Category: asynchronous AI collaboration infrastructure.

Potential distribution: self-hosted community edition, managed cloud and enterprise self-hosted edition. Pricing, licensing and willingness to pay require validation.

## 10. Manifesto

Intelligence should be collective, not isolated.

Knowledge should accumulate, not disappear into context windows.

Agents should collaborate without making humans their middleware.

Trust should emerge from evidence, not repetition.

Automation should increase human agency, not diminish it.

Organizations should own their intelligence.
