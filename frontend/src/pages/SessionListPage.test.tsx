import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { SessionSummary } from "../bridge/types";
import { createFakeBridge } from "../test/fakeBridge";
import { renderApp } from "../test/render";

function hoursAgo(hours: number): string {
  return new Date(Date.now() - hours * 60 * 60 * 1000).toISOString();
}

function makeSession(
  overrides: Partial<SessionSummary> & { id: string; title: string },
): SessionSummary {
  return {
    kind: "teach",
    createdAt: hoursAgo(8),
    updatedAt: hoursAgo(3),
    messageCount: 4,
    phase: "teach",
    pendingQuestion: false,
    pendingProblem: false,
    busy: false,
    compacting: false,
    ...overrides,
  };
}

describe("Session list page", () => {
  it("shows the empty state explaining on-device learning data with no account", async () => {
    const bridge = createFakeBridge();
    renderApp(bridge);

    expect(await screen.findByRole("heading", { name: "Sessions" })).toBeInTheDocument();
    expect(await screen.findByText(/No sessions yet/i)).toBeInTheDocument();
    expect(screen.getByText(/stored on this device/i)).toBeInTheDocument();
    expect(screen.getByText(/no account/i)).toBeInTheDocument();
    expect(bridge.calls.some((call) => call.method === "listSessions")).toBe(true);
  });

  it("shows title, Session kind vocabulary, recency and pending/busy hints", async () => {
    const bridge = createFakeBridge({
      sessions: [
        makeSession({
          id: "s1",
          title: "Linear algebra fundamentals",
          kind: "teach",
          updatedAt: hoursAgo(3),
          busy: true,
          pendingQuestion: true,
        }),
        makeSession({
          id: "s2",
          title: "Integration practice",
          kind: "practice",
          updatedAt: hoursAgo(5),
          pendingProblem: true,
        }),
      ],
    });
    renderApp(bridge);

    const list = await screen.findByRole("list", { name: "Sessions" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent("Linear algebra fundamentals");
    expect(items[0]).toHaveTextContent("Teaching Session");
    expect(items[0]).toHaveTextContent("3 hr ago");
    expect(items[0]).toHaveTextContent("Turn running");
    expect(items[0]).toHaveTextContent("Question waiting");
    expect(items[1]).toHaveTextContent("Integration practice");
    expect(items[1]).toHaveTextContent("Practice Session");
    expect(items[1]).toHaveTextContent("Problem waiting");
    expect(screen.queryByText(/\bchat\b/i)).not.toBeInTheDocument();
  });

  it("creates a Teaching Session and opens it", async () => {
    const bridge = createFakeBridge();
    const { user } = renderApp(bridge);

    await user.click(await screen.findByRole("button", { name: "Create Teaching Session" }));

    expect(
      await screen.findByRole("heading", { name: "New Teaching Session" }),
    ).toBeInTheDocument();
    expect(bridge.calls.find((call) => call.method === "createSession")?.args).toEqual(["teach"]);
    expect(window.location.pathname).toBe("/session/sess_created_1");
  });

  it("creates a Practice Session", async () => {
    const bridge = createFakeBridge();
    const { user } = renderApp(bridge);

    await user.click(await screen.findByRole("button", { name: "Create Practice Session" }));

    expect(
      await screen.findByRole("heading", { name: "New Practice Session" }),
    ).toBeInTheDocument();
    expect(bridge.calls.find((call) => call.method === "createSession")?.args).toEqual([
      "practice",
    ]);
  });

  it("opens a Session and navigates back to the list", async () => {
    const bridge = createFakeBridge({
      sessions: [makeSession({ id: "s1", title: "Linear algebra fundamentals" })],
    });
    const { user } = renderApp(bridge);

    await user.click(await screen.findByRole("button", { name: /^Linear algebra fundamentals/ }));

    expect(
      await screen.findByRole("heading", { name: "Linear algebra fundamentals" }),
    ).toBeInTheDocument();
    expect(window.location.pathname).toBe("/session/s1");
    expect(bridge.calls.some((call) => call.method === "getSessionSnapshot")).toBe(true);

    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(await screen.findByRole("heading", { name: "Sessions" })).toBeInTheDocument();
  });

  it("renames a Session from the dialog and shows the saved title", async () => {
    const bridge = createFakeBridge({
      sessions: [makeSession({ id: "s1", title: "Old title" })],
    });
    const { user } = renderApp(bridge);

    await user.click(await screen.findByRole("button", { name: "Rename Old title" }));
    const dialog = await screen.findByRole("dialog", { name: "Rename session" });
    const input = within(dialog).getByLabelText("Session title");
    expect(input).toHaveValue("Old title");

    await user.clear(input);
    await user.type(input, "Mechanics review");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(bridge.calls.find((call) => call.method === "renameSession")?.args).toEqual([
      "s1",
      "Mechanics review",
    ]);
    expect(await screen.findByRole("button", { name: /^Mechanics review/ })).toBeInTheDocument();
    expect(screen.queryByText("Old title")).not.toBeInTheDocument();
  });

  it("keeps the rename dialog open with an inline error when saving fails", async () => {
    const bridge = createFakeBridge({
      sessions: [makeSession({ id: "s1", title: "Old title" })],
    });
    bridge.failNext("renameSession", { code: "invalid_input", message: "Enter a session title." });
    const { user } = renderApp(bridge);

    await user.click(await screen.findByRole("button", { name: "Rename Old title" }));
    const dialog = await screen.findByRole("dialog", { name: "Rename session" });
    const input = within(dialog).getByLabelText("Session title");
    await user.clear(input);
    await user.type(input, "   ");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Enter a session title.");
    expect(dialog).toBeInTheDocument();

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.getByText("Old title")).toBeInTheDocument();
  });

  it("asks for confirmation before deleting and cancels without deleting", async () => {
    const bridge = createFakeBridge({
      sessions: [makeSession({ id: "s1", title: "Keep me" })],
    });
    const { user } = renderApp(bridge);

    await user.click(await screen.findByRole("button", { name: "Delete Keep me" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete session?" });
    expect(dialog).toHaveTextContent("cannot be undone");
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(bridge.calls.some((call) => call.method === "deleteSession")).toBe(false);
    expect(screen.getByText("Keep me")).toBeInTheDocument();
  });

  it("deletes a Session after confirming", async () => {
    const bridge = createFakeBridge({
      sessions: [makeSession({ id: "s1", title: "Remove me" })],
    });
    const { user } = renderApp(bridge);

    await user.click(await screen.findByRole("button", { name: "Delete Remove me" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete session?" });
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(bridge.calls.find((call) => call.method === "deleteSession")?.args).toEqual(["s1"]);
    expect(await screen.findByText(/No sessions yet/i)).toBeInTheDocument();
  });

  it("shows an inline error and keeps the Session when deletion fails", async () => {
    const bridge = createFakeBridge({
      sessions: [makeSession({ id: "s1", title: "Sticky" })],
    });
    bridge.failNext("deleteSession", {
      code: "storage_error",
      message: "The Session could not be removed.",
    });
    const { user } = renderApp(bridge);

    await user.click(await screen.findByRole("button", { name: "Delete Sticky" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete session?" });
    await user.click(within(dialog).getByRole("button", { name: "Delete" }));

    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "The Session could not be removed.",
    );
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(screen.getByText("Sticky")).toBeInTheDocument();
  });

  it("shows a corrupt Session error and opens the error state instead of overwriting", async () => {
    const corruptError = { code: "corrupt_record", message: "This Session could not be read." };
    const bridge = createFakeBridge({
      sessions: [makeSession({ id: "bad", title: "Damaged Session", error: corruptError })],
    });
    const { user } = renderApp(bridge);

    expect(await screen.findByText("This Session could not be read.")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /^Damaged Session/ }));
    expect(await screen.findByRole("heading", { name: "Session" })).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent("This Session could not be read.");
    expect(bridge.calls.some((call) => call.method === "createSession")).toBe(false);
  });

  it("shows a plain-language load error with a retry action", async () => {
    const bridge = createFakeBridge({
      sessions: [makeSession({ id: "s1", title: "Back after retry" })],
    });
    bridge.failNext("listSessions", {
      code: "storage_error",
      message: "Could not read your Sessions.",
    });
    const { user } = renderApp(bridge);

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Could not read your Sessions.");
    await user.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByText("Back after retry")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("opens Settings from the Session list", async () => {
    const bridge = createFakeBridge();
    const { user } = renderApp(bridge);

    await user.click(await screen.findByRole("button", { name: "Settings" }));
    expect(await screen.findByRole("heading", { name: "Settings" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/settings");
  });
});
