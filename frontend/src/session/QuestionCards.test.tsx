import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import type {
  QuestionAnswerRequest,
  QuestionAnswerView,
  QuestionCard,
  QuestionOption,
  TranscriptEntry,
} from "../bridge/types";
import { createSessionBridge, renderSession, type SessionTestBridge } from "./testUtils";

const AUTHORED_OPTIONS: QuestionOption[] = [
  { label: "Three", value: "3" },
  { label: "Four", value: "4" },
  { label: "Five", value: "5" },
  { label: "Six", value: "6" },
];

function quizCard(overrides: Partial<QuestionCard> = {}): QuestionCard {
  return {
    toolCallId: "call-q1",
    messageId: "msg-q1",
    occurrenceKey: "occ-q1",
    tool: "quiz",
    kind: "quiz",
    questionType: "predict",
    question: "What is $2 + 2$?",
    context: "Pick the correct result.",
    mode: "single-select",
    multiSelect: false,
    options: AUTHORED_OPTIONS,
    pending: true,
    revealRequired: false,
    ...overrides,
  };
}

function pendingCard(toolCallId: string): HTMLElement {
  const found = screen
    .getAllByTestId("pending-question")
    .find((element) => element.getAttribute("data-tool-call-id") === toolCallId);
  if (!found) throw new Error(`pending card ${toolCallId} not rendered`);
  return found;
}

function radioValues(card: HTMLElement): string[] {
  return within(card)
    .getAllByRole("radio")
    .map((element) => element.getAttribute("data-option-value") ?? "");
}

async function selectDisplayedOption(card: HTMLElement, index: number): Promise<string> {
  const radios = within(card).getAllByRole("radio");
  const value = radios[index]!.getAttribute("data-option-value") ?? "";
  if (value === "") throw new Error("index points at a non-option radio");
  fireEvent.click(radios[index]!);
  return value;
}

function snapshotWithAnswer(
  session: SessionTestBridge,
  req: QuestionAnswerRequest,
  card: QuestionCard,
): void {
  const current = session.snapshot();
  const answer: QuestionAnswerView = {
    selectedValues: req.selectedValues ?? [],
    selected: (req.selectedValues ?? []).map((value, i) => ({
      label: card.options?.find((o) => o.value === value)?.label ?? value,
      value,
      index: i + 1,
    })),
    options: (req.displayOptions ?? []).map((option, index) => ({
      label: option.label,
      value: option.value,
      index: index + 1,
    })),
    optionOrder: req.optionOrder,
    dontKnow: req.dontKnow ?? false,
    text: req.text,
    other: req.other,
    thinking: req.thinking,
    readingThinking: req.readingThinking,
    confidence: req.confidence ?? null,
    correct: req.dontKnow ? false : req.confidence === 90,
    answeredAt: new Date().toISOString(),
  };
  const answered: QuestionCard = {
    ...card,
    pending: false,
    answer,
    explanation: card.kind === "quiz" ? card.explanation : undefined,
    committedAnswer: card.kind === "explain" ? card.committedAnswer : undefined,
    correctValues: card.kind === "quiz" ? ["4"] : undefined,
  };
  session.replace({
    ...current,
    revision: current.revision + 1,
    pendingQuestions: [],
    transcript: [
      ...(current.transcript ?? []),
      { id: "answered", kind: "question", question: answered },
    ],
  });
}

beforeEach(() => {
  window.sessionStorage.clear();
});

describe("Pending Question cards", () => {
  it("renders a shuffled single-select quiz with letters, Confidence, Thinking, hidden answers and sends the display snapshot", async () => {
    const card = quizCard({
      explanation: "SECRET WHY",
      committedAnswer: "SECRET REFERENCE",
      correctValues: ["4"],
    });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    expect(element.textContent).toContain("Prediction");
    expect(element.textContent).toContain("What is ");
    expect(element.querySelector(".katex") !== null).toBe(true);
    expect(element.textContent).toContain("Pick the correct result.");
    expect(document.body.textContent).not.toContain("SECRET WHY");
    expect(document.body.textContent).not.toContain("SECRET REFERENCE");
    expect(screen.queryByRole("button", { name: "Why" })).not.toBeInTheDocument();

    const displayOrder = radioValues(element);
    expect(displayOrder).toHaveLength(4);
    expect([...displayOrder].sort()).toEqual(["3", "4", "5", "6"]);
    const radios = within(element).getAllByRole("radio");
    expect(radios.map((radio) => radio.getAttribute("data-option-letter"))).toEqual([
      "A",
      "B",
      "C",
      "D",
    ]);

    const slider = within(element).getByLabelText("Confidence") as HTMLInputElement;
    expect(slider.value).toBe("50");
    expect(element.textContent).toContain("50%");
    fireEvent.change(slider, { target: { value: "90" } });
    expect(slider.value).toBe("90");
    expect(element.textContent).toContain("90%");

    const thinking = within(element).getByLabelText("Your thinking");
    fireEvent.change(thinking, { target: { value: "Because addition combines." } });

    const submit = within(element).getByTestId("submit-answer");
    expect(submit).toBeDisabled();
    const firstValue = await selectDisplayedOption(element, 0);
    expect(radios[0]).toHaveAttribute("aria-checked", "true");
    expect(submit).not.toBeDisabled();

    let captured: QuestionAnswerRequest | null = null;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      captured = req;
      snapshotWithAnswer(session, req, card);
      return session.snapshot();
    });

    fireEvent.click(submit);
    await waitFor(() => expect(screen.queryByTestId("pending-question")).not.toBeInTheDocument());
    expect(captured).not.toBeNull();
    const req = captured!;
    expect(req.sessionId).toBe("s1");
    expect(req.toolCallId).toBe("call-q1");
    expect(req.selectedValues).toEqual([firstValue]);
    expect(req.dontKnow).toBe(false);
    expect(req.confidence).toBe(90);
    expect(req.thinking).toBe("Because addition combines.");
    expect(req.readingThinking).toBeUndefined();
    expect(req.other).toBeUndefined();
    expect(req.displayOptions?.map((option) => option.value)).toEqual(displayOrder);
    const authoredValues = AUTHORED_OPTIONS.map((option) => option.value);
    expect(req.optionOrder).toEqual(
      Object.fromEntries(
        displayOrder.map((value, index) => ["ABCD"[index]!, authoredValues.indexOf(value) + 1]),
      ),
    );
    expect(screen.getByTestId("answered-question")).toBeInTheDocument();
  });

  it("keeps a stable deterministic option order across reopen and varies by occurrence", async () => {
    const first = quizCard({
      toolCallId: "call-alpha",
      occurrenceKey: "occ-alpha",
      question: "Alpha question?",
    });
    const second = quizCard({
      toolCallId: "call-beta",
      occurrenceKey: "occ-beta",
      question: "Beta question?",
    });
    const session = createSessionBridge({
      snapshot: { revision: 1, pendingQuestions: [first, second] },
    });
    const { user } = renderSession(session);
    await waitFor(() => expect(screen.getAllByTestId("pending-question")).toHaveLength(2));

    const alphaBefore = radioValues(pendingCard("call-alpha"));
    const betaBefore = radioValues(pendingCard("call-beta"));
    expect(alphaBefore).toHaveLength(4);
    expect(betaBefore).toHaveLength(4);
    expect(alphaBefore).not.toEqual(betaBefore);

    await user.click(screen.getByRole("button", { name: "Back" }));
    await screen.findByRole("heading", { name: "Sessions" });
    await user.click(screen.getByRole("button", { name: /^Calculus Session/ }));
    await waitFor(() => expect(screen.getAllByTestId("pending-question")).toHaveLength(2));
    expect(radioValues(pendingCard("call-alpha"))).toEqual(alphaBefore);
    expect(radioValues(pendingCard("call-beta"))).toEqual(betaBefore);
  });

  it("supports multi-select quizzes without optionOrder and steps Confidence with arrow keys", async () => {
    const card = quizCard({
      toolCallId: "call-multi",
      occurrenceKey: "occ-multi",
      mode: "multi-select",
      multiSelect: true,
    });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    expect(element.textContent).toContain("select all that apply");
    const checkboxes = within(element).getAllByRole("checkbox");
    expect(checkboxes).toHaveLength(4);
    expect(checkboxes.every((box) => box.getAttribute("data-option-letter") === null)).toBe(true);

    const slider = within(element).getByLabelText("Confidence") as HTMLInputElement;
    fireEvent.keyDown(slider, { key: "ArrowRight" });
    expect(slider.value).toBe("70");
    expect(element.textContent).toContain("70%");

    const displayOrder = checkboxes.map((box) => box.getAttribute("data-option-value") ?? "");
    fireEvent.click(checkboxes[0]!);
    fireEvent.click(checkboxes[2]!);
    expect(checkboxes[0]).toHaveAttribute("aria-checked", "true");
    expect(checkboxes[2]).toHaveAttribute("aria-checked", "true");

    let captured: QuestionAnswerRequest | null = null;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      captured = req;
      snapshotWithAnswer(session, req, card);
      return session.snapshot();
    });
    fireEvent.click(within(element).getByTestId("submit-answer"));
    await waitFor(() => expect(screen.queryByTestId("pending-question")).not.toBeInTheDocument());
    expect(captured!.selectedValues).toEqual([displayOrder[0], displayOrder[2]]);
    expect(captured!.confidence).toBe(70);
    expect(captured!.optionOrder).toBeUndefined();
    expect(captured!.displayOptions).toHaveLength(4);
  });

  it("handles I don't know: clears selections, disables Confidence and omits it from the request", async () => {
    const card = quizCard();
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    const radios = within(element).getAllByRole("radio");
    const slider = within(element).getByLabelText("Confidence") as HTMLInputElement;
    fireEvent.click(radios[0]!);
    fireEvent.change(slider, { target: { value: "90" } });

    const idk = within(element).getByTestId("idk-option");
    fireEvent.click(idk);
    expect(idk).toHaveAttribute("aria-pressed", "true");
    expect(radios[0]).toHaveAttribute("aria-checked", "false");
    expect(slider).toBeDisabled();
    expect(element.textContent).toContain("—");

    fireEvent.click(radios[1]!);
    expect(idk).toHaveAttribute("aria-pressed", "false");
    expect(radios[1]).toHaveAttribute("aria-checked", "true");
    expect(slider).not.toBeDisabled();

    fireEvent.click(idk);
    expect(radios[1]).toHaveAttribute("aria-checked", "false");
    expect(slider).toBeDisabled();

    let captured: QuestionAnswerRequest | null = null;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      captured = req;
      snapshotWithAnswer(session, req, card);
      return session.snapshot();
    });
    fireEvent.click(within(element).getByTestId("submit-answer"));
    await waitFor(() => expect(screen.queryByTestId("pending-question")).not.toBeInTheDocument());
    expect(captured!.dontKnow).toBe(true);
    expect(captured!.selectedValues).toEqual([]);
    expect("confidence" in captured!).toBe(false);
    expect(captured!.thinking).toBeUndefined();
  });

  it("sends default Confidence 50 on an untouched real quiz answer", async () => {
    const card = quizCard();
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    await selectDisplayedOption(element, 0);
    let captured: QuestionAnswerRequest | null = null;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      captured = req;
      snapshotWithAnswer(session, req, card);
      return session.snapshot();
    });
    fireEvent.click(within(element).getByTestId("submit-answer"));
    await waitFor(() => expect(screen.queryByTestId("pending-question")).not.toBeInTheDocument());
    expect(captured!.confidence).toBe(50);
  });

  it("shows the submitting state and ignores a synchronous double submission", async () => {
    const card = quizCard({ toolCallId: "call-once", occurrenceKey: "occ-once" });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    await selectDisplayedOption(element, 0);

    session.handle("submitQuestionAnswer", () => new Promise(() => {}));
    const submit = within(element).getByTestId("submit-answer");
    fireEvent.click(submit);
    fireEvent.click(submit);
    const submitting = await within(element).findByRole("button", { name: "Submitting…" });
    expect(submitting).toBeDisabled();
    fireEvent.click(submitting);
    expect(
      session.bridge.calls.filter((call) => call.method === "submitQuestionAnswer"),
    ).toHaveLength(1);
  });

  it("shows a plain-language submission error, allows retry, then blocks resubmission", async () => {
    const card = quizCard({ toolCallId: "call-retry", occurrenceKey: "occ-retry" });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    await selectDisplayedOption(element, 0);

    let attempt = 0;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      attempt += 1;
      if (attempt === 1) {
        throw { code: "busy", message: "A Turn is already running. Wait for it to finish." };
      }
      return session.snapshot();
    });
    fireEvent.click(within(element).getByTestId("submit-answer"));
    expect(await within(element).findByRole("alert")).toHaveTextContent(
      "A Turn is already running. Wait for it to finish.",
    );
    const retryButton = within(element).getByRole("button", { name: "Submit answer" });
    expect(retryButton).not.toBeDisabled();

    fireEvent.click(retryButton);
    const submitted = await within(element).findByRole("button", { name: "Submitted" });
    expect(submitted).toBeDisabled();
    fireEvent.click(submitted);
    expect(
      session.bridge.calls.filter((call) => call.method === "submitQuestionAnswer"),
    ).toHaveLength(2);
  });

  it("renders free-text Recall questions, sends answer and Thinking, and reveals the committed Answer only after submission", async () => {
    const card = quizCard({
      toolCallId: "call-recall",
      occurrenceKey: "occ-recall",
      tool: "recall",
      kind: "explain",
      mode: "text",
      questionType: undefined,
      question: "State the derivative of $x^2$.",
      context: "In your own words.",
      committedAnswer: "The derivative is $2x$.",
      explanation: "unused",
      options: null,
      correctValues: null,
    });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    expect(element.textContent).toContain("Recall");
    expect(element.textContent).not.toContain("The derivative is");
    expect(within(element).queryByLabelText("Confidence")).not.toBeInTheDocument();
    expect(within(element).queryByTestId("idk-option")).not.toBeInTheDocument();
    expect(within(element).queryByRole("button", { name: "Answer" })).not.toBeInTheDocument();

    fireEvent.change(within(element).getByLabelText("Your answer"), {
      target: { value: "The rate of change" },
    });
    fireEvent.change(within(element).getByLabelText("Your thinking"), {
      target: { value: "Power rule" },
    });
    expect(within(element).getByRole("button", { name: "Submit answer" })).not.toBeDisabled();

    let captured: QuestionAnswerRequest | null = null;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      captured = req;
      snapshotWithAnswer(session, req, card);
      return session.snapshot();
    });
    fireEvent.click(within(element).getByTestId("submit-answer"));
    await screen.findByTestId("answered-question");
    expect(captured).toEqual({
      sessionId: "s1",
      toolCallId: "call-recall",
      thinking: "Power rule",
      text: "The rate of change",
    });

    const answered = screen.getByTestId("answered-question");
    expect(answered.textContent).toContain("The rate of change");
    expect(answered.textContent).toContain("Power rule");
    expect(answered.textContent).not.toContain("Correct");
    expect(answered.textContent).not.toContain("Incorrect");
    expect(within(answered).queryByRole("button", { name: "Why" })).not.toBeInTheDocument();
    expect(answered.textContent).not.toContain("The derivative is");
    const answerButton = within(answered).getByRole("button", { name: "Answer" });
    fireEvent.click(answerButton);
    await waitFor(() => expect(document.body.textContent).toContain("The derivative is"));
  });

  it("supports ask_user_question options with descriptions, Other input and authored order with optionOrder", async () => {
    const card = quizCard({
      toolCallId: "call-ask",
      occurrenceKey: "occ-ask",
      tool: "ask_user_question",
      kind: "ask",
      questionType: undefined,
      mode: "single-select",
      question: "Which format suits you?",
      options: [
        { label: "Short", value: "short", description: "Brief form using $x$." },
        { label: "Long", value: "long", description: "Extended form." },
      ],
    });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    expect(element.textContent).toContain("Question");
    expect(within(element).queryByLabelText("Confidence")).not.toBeInTheDocument();
    expect(element.querySelector(".katex") !== null).toBe(true);
    const radios = within(element).getAllByRole("radio");
    expect(radios.map((radio) => radio.getAttribute("data-option-value") ?? "")).toEqual([
      "short",
      "long",
      "",
    ]);
    expect(radios[0]!.getAttribute("data-option-letter")).toBe("A");
    expect(radios[1]!.getAttribute("data-option-letter")).toBe("B");

    const otherToggle = within(element).getByTestId("other-option-toggle");
    const otherInput = within(element).getByLabelText("Other answer");
    fireEvent.click(otherToggle);
    expect(otherToggle).toHaveAttribute("aria-checked", "true");
    expect(radios[0]).toHaveAttribute("aria-checked", "false");
    fireEvent.change(otherInput, { target: { value: "custom" } });

    fireEvent.click(radios[0]!);
    expect(radios[0]).toHaveAttribute("aria-checked", "true");
    expect(otherToggle).toHaveAttribute("aria-checked", "false");
    fireEvent.click(otherToggle);
    expect(radios[0]).toHaveAttribute("aria-checked", "false");
    expect(otherToggle).toHaveAttribute("aria-checked", "true");

    let captured: QuestionAnswerRequest | null = null;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      captured = req;
      snapshotWithAnswer(session, req, card);
      return session.snapshot();
    });
    fireEvent.click(within(element).getByTestId("submit-answer"));
    await screen.findByTestId("answered-question");
    expect(captured!.selectedValues).toEqual([]);
    expect(captured!.other).toBe("custom");
    expect(captured!.optionOrder).toEqual({ A: 1, B: 2 });
    expect(captured!.displayOptions?.map((option) => option.value)).toEqual(["short", "long"]);
    expect(captured!.dontKnow).toBeUndefined();
    expect(captured!.confidence).toBeUndefined();

    const answered = screen.getByTestId("answered-question");
    expect(answered.textContent).toContain("custom");
    expect(answered.textContent).not.toContain("Correct");
    expect(answered.textContent).not.toContain("Incorrect");
    expect(within(answered).queryByRole("button", { name: "Why" })).not.toBeInTheDocument();
  });

  it("supports multi-select ask options together with Other and free-text ask mode", async () => {
    const multi = quizCard({
      toolCallId: "call-multi-ask",
      occurrenceKey: "occ-multi-ask",
      tool: "ask_user_question",
      kind: "ask",
      questionType: undefined,
      mode: "multi-select",
      multiSelect: true,
      question: "Which topics?",
      options: [
        { label: "Option A", value: "a" },
        { label: "Option B", value: "b" },
      ],
    });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [multi] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    const checkboxes = within(element)
      .getAllByRole("checkbox")
      .filter((box) => box.getAttribute("data-option-value") !== null);
    expect(checkboxes).toHaveLength(2);
    fireEvent.click(checkboxes[0]!);
    fireEvent.click(checkboxes[1]!);
    fireEvent.click(within(element).getByTestId("other-option-toggle"));
    fireEvent.change(within(element).getByLabelText("Other answer"), {
      target: { value: "and proofs" },
    });

    let captured: QuestionAnswerRequest | null = null;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      captured = req;
      snapshotWithAnswer(session, req, multi);
      return session.snapshot();
    });
    fireEvent.click(within(element).getByTestId("submit-answer"));
    await waitFor(() => expect(screen.queryByTestId("pending-question")).not.toBeInTheDocument());
    expect(captured!.selectedValues).toEqual(["a", "b"]);
    expect(captured!.other).toBe("and proofs");
    expect(captured!.optionOrder).toBeUndefined();
  });

  it("supports free-text ask mode without options", async () => {
    const card = quizCard({
      toolCallId: "call-text-ask",
      occurrenceKey: "occ-text-ask",
      tool: "ask_user_question",
      kind: "ask",
      questionType: undefined,
      mode: "text",
      question: "What are you studying?",
      options: null,
    });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    expect(within(element).queryByRole("radio")).not.toBeInTheDocument();
    expect(within(element).queryByTestId("other-option-toggle")).not.toBeInTheDocument();
    fireEvent.change(within(element).getByLabelText("Your answer"), {
      target: { value: "Linear algebra" },
    });
    fireEvent.change(within(element).getByLabelText("Your thinking"), {
      target: { value: "Exam soon" },
    });
    let captured: QuestionAnswerRequest | null = null;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      captured = req;
      snapshotWithAnswer(session, req, card);
      return session.snapshot();
    });
    fireEvent.click(within(element).getByTestId("submit-answer"));
    await waitFor(() => expect(screen.queryByTestId("pending-question")).not.toBeInTheDocument());
    expect(captured).toEqual({
      sessionId: "s1",
      toolCallId: "call-text-ask",
      thinking: "Exam soon",
      text: "Linear algebra",
    });
  });

  it("gates a teach check behind Check your understanding and sends reading Thinking", async () => {
    const card = quizCard({
      toolCallId: "call-check",
      occurrenceKey: "occ-check",
      questionType: "check",
      revealRequired: true,
      question: "Which identity holds?",
    });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const collapsed = await screen.findByTestId("pending-question");
    expect(collapsed).toHaveAttribute("data-reveal-gate", "collapsed");
    expect(document.body.textContent).not.toContain("Which identity holds?");
    expect(within(collapsed).queryAllByRole("radio")).toHaveLength(0);
    const reading = within(collapsed).getByLabelText("Thinking while reading");
    fireEvent.change(reading, { target: { value: "Reading notes first" } });
    expect(collapsed.textContent).toContain("Check your understanding");
    fireEvent.click(within(collapsed).getByRole("button", { name: /Check your understanding/ }));

    await screen.findByText(/Which identity holds/);
    const expanded = pendingCard("call-check");
    expect(within(expanded).getAllByRole("radio")).toHaveLength(4);
    expect(within(expanded).getByLabelText("Thinking while reading")).toHaveValue(
      "Reading notes first",
    );
    await selectDisplayedOption(expanded, 0);
    fireEvent.change(within(expanded).getByLabelText("Your thinking"), {
      target: { value: "Answer reasoning" },
    });
    let captured: QuestionAnswerRequest | null = null;
    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      captured = req;
      snapshotWithAnswer(session, req, card);
      return session.snapshot();
    });
    fireEvent.click(within(expanded).getByTestId("submit-answer"));
    await waitFor(() => expect(screen.queryByTestId("pending-question")).not.toBeInTheDocument());
    expect(captured!.readingThinking).toBe("Reading notes first");
    expect(captured!.thinking).toBe("Answer reasoning");
  });

  it("opens predict questions immediately even when revealRequired is set", async () => {
    const card = quizCard({
      toolCallId: "call-predict",
      occurrenceKey: "occ-predict",
      questionType: "predict",
      revealRequired: true,
      question: "Predict the sign of the slope.",
    });
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: [card] } });
    renderSession(session);
    const element = await screen.findByTestId("pending-question");
    expect(element).not.toHaveAttribute("data-reveal-gate");
    expect(document.body.textContent).toContain("Predict the sign of the slope.");
    expect(within(element).getAllByRole("radio")).toHaveLength(4);
    expect(
      within(element).queryByRole("button", { name: /Check your understanding/ }),
    ).not.toBeInTheDocument();
  });

  it("renders labels for all five Question tools", async () => {
    const cards = [
      quizCard({ toolCallId: "t-probe", occurrenceKey: "o-probe", tool: "probe" }),
      quizCard({ toolCallId: "t-check", occurrenceKey: "o-check", questionType: "check" }),
      quizCard({
        toolCallId: "t-explain",
        occurrenceKey: "o-explain",
        tool: "explain",
        kind: "explain",
        mode: "text",
        options: null,
      }),
      quizCard({
        toolCallId: "t-recall",
        occurrenceKey: "o-recall",
        tool: "recall",
        kind: "explain",
        mode: "text",
        options: null,
      }),
      quizCard({
        toolCallId: "t-ask",
        occurrenceKey: "o-ask",
        tool: "ask_user_question",
        kind: "ask",
        mode: "text",
        options: null,
      }),
    ];
    const session = createSessionBridge({ snapshot: { revision: 1, pendingQuestions: cards } });
    renderSession(session);
    await waitFor(() => expect(screen.getAllByTestId("pending-question")).toHaveLength(5));
    expect(pendingCard("t-probe").textContent).toContain("Probe");
    expect(pendingCard("t-check").textContent).toContain("Check");
    expect(pendingCard("t-explain").textContent).toContain("Explain");
    expect(pendingCard("t-recall").textContent).toContain("Recall");
    expect(pendingCard("t-ask").textContent).toContain("Question");
  });

  it("lets sibling pending cards be answered in any order and starts continuation after the last", async () => {
    const first = quizCard({
      toolCallId: "call-sib-1",
      occurrenceKey: "occ-sib-1",
      question: "First sibling?",
    });
    const second = quizCard({
      toolCallId: "call-sib-2",
      occurrenceKey: "occ-sib-2",
      question: "Second sibling?",
    });
    const session = createSessionBridge({
      snapshot: { revision: 1, pendingQuestions: [first, second] },
    });
    renderSession(session);
    await waitFor(() => expect(screen.getAllByTestId("pending-question")).toHaveLength(2));
    const submitted: string[] = [];

    session.handle("submitQuestionAnswer", (req: QuestionAnswerRequest) => {
      submitted.push(req.toolCallId);
      const current = session.snapshot();
      const remaining = (current.pendingQuestions ?? []).filter(
        (question) => question.toolCallId !== req.toolCallId,
      );
      const source = req.toolCallId === first.toolCallId ? first : second;
      const answer: QuestionAnswerView = {
        selectedValues: req.selectedValues ?? [],
        selected: [],
        options: (req.displayOptions ?? []).map((option, index) => ({
          label: option.label,
          value: option.value,
          index: index + 1,
        })),
        optionOrder: req.optionOrder,
        dontKnow: false,
        confidence: req.confidence ?? null,
        correct: true,
        answeredAt: new Date().toISOString(),
      };
      const entries: TranscriptEntry[] = [
        ...(current.transcript ?? []),
        {
          id: `answered-${req.toolCallId}`,
          kind: "question",
          question: { ...source, pending: false, answer, correctValues: ["4"], explanation: "Why" },
        },
      ];
      const isLast = remaining.length === 0;
      session.replace({
        ...current,
        revision: current.revision + 1,
        pendingQuestions: remaining,
        transcript: entries,
        ...(isLast
          ? {
              session: { ...current.session, busy: true },
              activeTurn: {
                turnId: "turn-continuation",
                sessionId: "s1",
                status: "running",
                streamingText: "Continuing after siblings",
                startedAt: new Date().toISOString(),
              },
            }
          : {}),
      });
      return session.snapshot();
    });

    const secondCard = pendingCard(second.toolCallId);
    await selectDisplayedOption(secondCard, 0);
    fireEvent.click(within(secondCard).getByTestId("submit-answer"));
    await waitFor(() =>
      expect(
        screen
          .queryAllByTestId("pending-question")
          .some((el) => el.getAttribute("data-tool-call-id") === second.toolCallId),
      ).toBe(false),
    );
    expect(pendingCard(first.toolCallId)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument();
    expect(submitted).toEqual([second.toolCallId]);

    const firstCard = pendingCard(first.toolCallId);
    await selectDisplayedOption(firstCard, 0);
    fireEvent.click(within(firstCard).getByTestId("submit-answer"));
    await waitFor(() => expect(screen.queryAllByTestId("pending-question")).toHaveLength(0));
    expect(submitted).toEqual([second.toolCallId, first.toolCallId]);
    expect(await screen.findByRole("button", { name: "Stop" })).toBeInTheDocument();
    expect(await screen.findByText("Continuing after siblings")).toBeInTheDocument();
  });
});

describe("Answered Question cards", () => {
  function answeredCard(
    toolCallId: string,
    answer: Partial<QuestionAnswerView>,
    overrides: Partial<QuestionCard> = {},
  ): QuestionCard {
    const displayOptions = AUTHORED_OPTIONS.map((option, index) => ({
      label: option.label,
      value: option.value,
      index: index + 1,
    }));
    return quizCard({
      toolCallId,
      occurrenceKey: `occ-${toolCallId}`,
      pending: false,
      questionType: "check",
      options: AUTHORED_OPTIONS,
      correctValues: ["4"],
      explanation: `Explanation for ${toolCallId}`,
      answer: {
        selectedValues: ["4"],
        selected: [{ label: "Four", value: "4", index: 2 }],
        options: displayOptions,
        optionOrder: { A: 1, B: 2, C: 3, D: 4 },
        dontKnow: false,
        confidence: 70,
        correct: true,
        answeredAt: new Date().toISOString(),
        ...answer,
      },
      ...overrides,
    });
  }

  it("shows Correct/Incorrect/Didn't know verdicts, highlighted options, confidence, thinking and collapsible Why", async () => {
    const correct = answeredCard("ans-correct", {
      selectedValues: ["4"],
      selected: [{ label: "Four", value: "4", index: 2 }],
      correct: true,
      confidence: 70,
      thinking: "Because two plus two is four.",
    });
    const incorrect = answeredCard("ans-wrong", {
      selectedValues: ["3"],
      selected: [{ label: "Three", value: "3", index: 1 }],
      correct: false,
      confidence: 30,
    });
    const idk = answeredCard("ans-idk", {
      selectedValues: [],
      selected: [],
      dontKnow: true,
      correct: false,
      confidence: null,
    });
    const session = createSessionBridge({
      snapshot: {
        transcript: [
          { id: "q-c", kind: "question", question: correct },
          { id: "q-w", kind: "question", question: incorrect },
          { id: "q-i", kind: "question", question: idk },
        ],
      },
    });
    renderSession(session);
    await waitFor(() => expect(screen.getAllByTestId("answered-question")).toHaveLength(3));
    const cards = screen.getAllByTestId("answered-question");
    expect(cards).toHaveLength(3);

    const correctText = cards[0]!.textContent ?? "";
    expect(correctText).toContain("Check");
    expect(correctText).toContain("Correct");
    expect(correctText).not.toContain("Incorrect");
    expect(correctText).toContain("Because two plus two is four.");
    expect(correctText).toContain("70%");
    expect(cards[0]!.querySelector('[data-option-index="2"]')?.getAttribute("data-selected")).toBe(
      "true",
    );
    expect(cards[0]!.querySelector('[data-option-index="2"]')?.getAttribute("data-correct")).toBe(
      "true",
    );
    expect(cards[0]!.querySelector('[data-option-index="1"]')?.getAttribute("data-correct")).toBe(
      "false",
    );
    expect(cards[0]!.querySelector('[data-option-letter="A"]')?.textContent).toBe("A");
    expect(cards[0]!.textContent).not.toContain("Explanation for ans-correct");
    fireEvent.click(within(cards[0]!).getByRole("button", { name: "Why" }));
    await waitFor(() => expect(cards[0]!.textContent).toContain("Explanation for ans-correct"));

    const wrongText = cards[1]!.textContent ?? "";
    expect(wrongText).toContain("Incorrect");
    expect(wrongText).toContain("30%");
    expect(cards[1]!.querySelector('[data-option-index="1"]')?.getAttribute("data-selected")).toBe(
      "true",
    );
    expect(cards[1]!.querySelector('[data-option-index="1"]')?.getAttribute("data-correct")).toBe(
      "false",
    );
    expect(cards[1]!.querySelector('[data-option-index="2"]')?.getAttribute("data-correct")).toBe(
      "true",
    );
    expect(
      cards[1]!.querySelector('[data-option-index="2"]')?.getAttribute("data-selected"),
    ).toBeNull();

    const idkText = cards[2]!.textContent ?? "";
    expect(idkText).toContain("Didn't know");
    expect(idkText).toContain("Answered “I don't know”");
    expect(within(cards[2]!).queryByTestId("answered-confidence")).not.toBeInTheDocument();
    expect(cards[2]!.querySelector('[data-option-index="2"]')?.getAttribute("data-correct")).toBe(
      "true",
    );
    expect(
      cards[2]!.querySelector('[data-option-index="2"]')?.getAttribute("data-selected"),
    ).toBeNull();
  });

  it("renders ungraded answered ask cards without verdicts or correctness marks", async () => {
    const card = quizCard({
      toolCallId: "ans-ask",
      occurrenceKey: "occ-ans-ask",
      tool: "ask_user_question",
      kind: "ask",
      questionType: undefined,
      mode: "single-select",
      question: "Which format?",
      options: [
        { label: "Short", value: "short", description: "Brief $x$." },
        { label: "Long", value: "long" },
      ],
      pending: false,
      answer: {
        selectedValues: ["short"],
        selected: [{ label: "Short", value: "short", index: 1 }],
        options: [
          { label: "Short", value: "short", index: 1 },
          { label: "Long", value: "long", index: 2 },
        ],
        optionOrder: { A: 1, B: 2 },
        dontKnow: false,
        answeredAt: new Date().toISOString(),
      },
    });
    const session = createSessionBridge({
      snapshot: { transcript: [{ id: "q-ask", kind: "question", question: card }] },
    });
    renderSession(session);
    const answered = await screen.findByTestId("answered-question");
    const text = answered.textContent ?? "";
    expect(text).toContain("Question");
    expect(text).toContain("Short");
    expect(text).not.toContain("Correct");
    expect(text).not.toContain("Incorrect");
    expect(answered.querySelector('[data-option-index="1"]')?.getAttribute("data-selected")).toBe(
      "true",
    );
    expect(
      answered.querySelector('[data-option-index="1"]')?.getAttribute("data-correct"),
    ).toBeNull();
    expect(answered.querySelector('[data-option-letter="A"]')).not.toBeNull();
    expect(within(answered).queryByRole("button", { name: "Why" })).not.toBeInTheDocument();
    expect(within(answered).queryByRole("button", { name: "Answer" })).not.toBeInTheDocument();
  });
});
