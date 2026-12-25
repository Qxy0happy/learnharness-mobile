import type * as Domain from "../../bindings/github.com/Qxy0happy/learnharness-mobile/internal/domain/index.js";

export type AppError = Domain.AppError;
export type ModelRef = Domain.ModelRef;
export type ModelInfo = Domain.ModelInfo;
export type ProviderConfigInput = Domain.ProviderConfigInput;
export type ProviderConfigView = Domain.ProviderConfigView;
export type Readiness = Domain.Readiness;
export type SessionEvent = Domain.SessionEvent;
export type StartTurnRequest = Domain.StartTurnRequest;
export type QuestionAnswerRequest = Domain.QuestionAnswerRequest;
export type PracticeThinkingRequest = Domain.PracticeThinkingRequest;
export type ConcludePracticeRequest = Domain.ConcludePracticeRequest;
export type Attachment = Domain.Attachment;
export type AttachmentImportResult = Domain.AttachmentImportResult;
export type QuestionOption = Domain.QuestionOption;
export type AnsweredOption = Domain.AnsweredOption;
export type QuestionAnswerView = Domain.QuestionAnswerView;
export type QuestionCard = Domain.QuestionCard;
export type TranscriptEntry = Domain.TranscriptEntry;
export type PracticeCard = Domain.PracticeCard;
export type CompactionNotice = Domain.CompactionNotice;
export type PracticeView = Domain.PracticeView;
export type ActiveTurnView = Domain.ActiveTurnView;
export type PlanNode = Domain.PlanNode;
export type PlanEdge = Domain.PlanEdge;
export type PlanTree = Domain.PlanTree;

export type SessionSummary = Domain.SessionSummary;
export type SessionSnapshot = Domain.SessionSnapshot;

export type SettingsView = Domain.SettingsView;

export type SessionKind = "teach" | "practice";

/**
 * The single boundary between the React app and the Wails service. Every
 * screen talks to this interface; tests inject a fake implementation and the
 * real implementation wraps the generated bindings and events.
 */
export interface AppBridge {
  listSessions(): Promise<SessionSummary[]>;
  getSessionSnapshot(sessionId: string): Promise<SessionSnapshot>;
  createSession(kind: SessionKind): Promise<SessionSnapshot>;
  renameSession(sessionId: string, title: string): Promise<void>;
  deleteSession(sessionId: string): Promise<void>;
  changeSessionModel(sessionId: string, model: ModelRef): Promise<SessionSnapshot>;
  startTurn(req: StartTurnRequest): Promise<SessionSnapshot>;
  stopActiveTurn(): Promise<boolean>;
  retryTurn(sessionId: string): Promise<SessionSnapshot>;
  submitQuestionAnswer(req: QuestionAnswerRequest): Promise<SessionSnapshot>;
  submitPracticeThinking(req: PracticeThinkingRequest): Promise<SessionSnapshot>;
  concludePracticeProblem(req: ConcludePracticeRequest): Promise<SessionSnapshot>;
  requestNextPracticeProblem(sessionId: string): Promise<SessionSnapshot>;
  pickAttachments(sessionId: string): Promise<AttachmentImportResult>;
  listAttachments(sessionId: string): Promise<Attachment[]>;
  getSettings(): Promise<SettingsView>;
  saveProviderConfig(req: ProviderConfigInput): Promise<SettingsView>;
  saveAPIKey(provider: string, key: string): Promise<SettingsView>;
  deleteAPIKey(provider: string): Promise<SettingsView>;
  setDefaultModel(model: ModelRef): Promise<SettingsView>;
  fetchModels(provider: string): Promise<ModelInfo[]>;
  onSessionEvent(handler: (event: SessionEvent) => void): () => void;
  onForegroundStop(handler: () => void): () => void;
}
