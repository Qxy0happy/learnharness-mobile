import { screen } from "@testing-library/react";
import { page } from "vitest/browser";
import { expect, it } from "vitest";
import { createFakeBridge } from "../test/fakeBridge";
import { renderApp } from "../test/render";

function assertNoHorizontalOverflow() {
  const width = window.innerWidth;
  const elements = document.querySelectorAll("button, input, h1, h2, p, li, label, time");
  for (const element of elements) {
    const rect = element.getBoundingClientRect();
    if (rect.width === 0 && rect.height === 0) continue;
    expect(rect.left, element.outerHTML.slice(0, 120)).toBeGreaterThanOrEqual(-0.5);
    expect(rect.right, element.outerHTML.slice(0, 120)).toBeLessThanOrEqual(width + 0.5);
  }
  expect(document.documentElement.scrollWidth).toBeLessThanOrEqual(width);
}

it("fits the Session list within a 360px phone viewport", async () => {
  await page.viewport(360, 800);
  try {
    const bridge = createFakeBridge({
      sessions: [
        {
          id: "s1",
          title: "Averyveryveryveryveryverylongunbrokensessiontitlethatmustwrapathreesixty",
          kind: "teach",
          createdAt: new Date().toISOString(),
          updatedAt: new Date().toISOString(),
          messageCount: 2,
          phase: "teach",
          pendingQuestion: true,
          pendingProblem: true,
          busy: true,
          compacting: true,
        },
      ],
    });
    renderApp(bridge);

    await screen.findByText(/Averyveryveryvery/);
    expect(screen.getByRole("button", { name: /^Averyveryveryvery/ })).toBeInTheDocument();
    assertNoHorizontalOverflow();
  } finally {
    await page.viewport(390, 844);
  }
});

it("fits Settings within a 360px phone viewport", async () => {
  await page.viewport(360, 800);
  try {
    const bridge = createFakeBridge({
      settings: {
        providers: [
          {
            provider: "openai-compatible",
            label: "OpenAI-compatible",
            baseUrl: "https://api.openai.com/v1",
            defaultBaseUrl: "https://api.openai.com/v1",
            hasApiKey: true,
            maskedApiKey: "••••••••abcd",
          },
          {
            provider: "anthropic",
            label: "Anthropic",
            baseUrl: "",
            defaultBaseUrl: "https://api.anthropic.com",
            hasApiKey: false,
          },
        ],
        defaultModel: {
          provider: "openai-compatible",
          modelId: "provider-model-with-a-very-long-unbroken-model-identifier-2026",
        },
      },
    });
    renderApp(bridge, { path: "/settings" });

    await screen.findByRole("radio", { name: "OpenAI-compatible" });
    assertNoHorizontalOverflow();
  } finally {
    await page.viewport(390, 844);
  }
});
