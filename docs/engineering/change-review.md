# Commits and pull requests

## Atomic, semantic commits

- Use Conventional Commits: `type(scope): imperative summary`.
- Examples: `feat(api): register a tenant and its admin`,
  `fix(auth): reject expired sessions`, `test(desktop): cover invalid login`.
- One coherent change per commit. Keep its required tests, migration, and
  documentation together when they are necessary for that change to work.
- Each commit must leave its branch buildable and its relevant tests passing.
  Do not split tightly coupled changes into artificially broken commits.
- Do not mix unrelated refactors, formatting, dependency upgrades, generated
  scaffolding, or configuration changes with feature behavior.
- Include generated bindings and visual baselines only with the change that
  requires them, and explain how they were produced/reviewed.
- Never commit secrets, temporary outputs, or another agent's work.
- Do not rewrite published history or force-push without explicit coordination.

## Feature-scoped, reviewable PRs

- PRs are scoped by feature or coherent prerequisite, **not by agent**.
  An agent may deliver multiple PRs. Avoid a single frontend/backend/QA mega-PR.
- Each PR answers one clear review question and includes tests for that change.
  Do not defer essential correctness/security tests to a later QA PR.
- Prefer a small, independently reviewable vertical behavior where practical.
  Necessary infrastructure can be a separate prerequisite PR.
- Keep unrelated cleanup, speculative abstractions, and future features out.
  Split by coherent behavior rather than an arbitrary line-count limit.
- If a feature needs multiple agents, designate one PR owner; coordinate paths
  or stack focused prerequisites instead of making agents edit the same branch.
- State the base/dependencies for stacked PRs. Clearly distinguish checks that
  pass now from acceptance checks blocked by an unmerged dependency.
- Merge only after review and required checks. No autonomous merging.

## PR description

```markdown
## Outcome
What observable behavior or prerequisite does this PR deliver?

## Scope
- Included:
- Deliberately excluded:

## Dependencies
Base branch and any prerequisite PRs; say “none” when independent.

## Verification
Exact commands run, results, and unexecuted/blocked checks.
For UI: reviewed screenshots/baseline changes and viewport.
For data/auth: migration, RLS, privilege, rollback and failure checks as applicable.

## Risks
Compatibility, rollout/recovery considerations, and known limitations.
```

Reviewers should be able to understand and verify a PR without reconstructing
the entire project's implementation history.
