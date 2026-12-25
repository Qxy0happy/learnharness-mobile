import type { PlanTree } from "../bridge/types";

/**
 * Inline read-only Plan card. Nodes carry their titles/summaries and the
 * dependency edges are listed in readable text for phone widths (no side
 * panel or pan/zoom surface).
 */
export function PlanCard({ plan }: { plan: PlanTree }) {
  const nodes = plan.nodes ?? [];
  const edges = plan.edges ?? [];
  const titleById = new Map(nodes.map((node) => [node.id, node.title]));

  return (
    <section
      data-testid="plan-card"
      aria-label="Plan"
      className="rounded-2xl border border-border bg-surface p-4"
    >
      <div className="mb-2 flex items-center justify-between gap-2 text-xs font-semibold uppercase tracking-wide text-muted">
        <span>Plan</span>
        {plan.version ? (
          <span className="font-mono text-[11px] normal-case tracking-normal text-muted">
            v{plan.version}
          </span>
        ) : null}
      </div>

      {nodes.length === 0 ? (
        <p className="text-sm text-muted">No steps in this Plan yet.</p>
      ) : (
        <ol className="space-y-2">
          {nodes.map((node, index) => {
            const dependencies = edges
              .filter((edge) => edge.to === node.id)
              .map((edge) => titleById.get(edge.from) ?? edge.from);
            return (
              <li
                key={node.id}
                className="flex gap-2 rounded-xl border border-border/70 bg-background/40 p-3"
              >
                <span
                  aria-hidden="true"
                  className="mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full border border-border text-[11px] font-semibold text-muted"
                >
                  {index + 1}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="break-words text-base font-medium leading-snug text-foreground">
                    {node.title}
                  </div>
                  {node.summary ? (
                    <p className="mt-1 break-words text-sm leading-snug text-muted">
                      {node.summary}
                    </p>
                  ) : null}
                  {dependencies.length > 0 ? (
                    <p className="mt-1 break-words text-xs text-muted">
                      Depends on: {dependencies.join(", ")}
                    </p>
                  ) : null}
                </div>
              </li>
            );
          })}
        </ol>
      )}

      {edges.length > 0 ? (
        <div className="mt-3">
          <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted">
            Dependencies
          </div>
          <ul className="space-y-1 text-sm text-muted">
            {edges.map((edge, index) => (
              <li key={`${edge.from}-${edge.to}-${index}`} className="break-words">
                {titleById.get(edge.from) ?? edge.from} → {titleById.get(edge.to) ?? edge.to}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}
