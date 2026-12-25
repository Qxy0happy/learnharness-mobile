package app

import "github.com/Qxy0happy/learnharness-mobile/internal/domain"

// StartTurn delegates Turn admission and execution to the engine and returns
// the fresh snapshot after synchronous validation and persistence.
func (s *Service) StartTurn(req domain.StartTurnRequest) (domain.SessionSnapshot, error) {
	if err := s.eng.StartTurn(req.SessionID, req.Text, req.AttachmentIDs); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return s.GetSessionSnapshot(req.SessionID)
}

// StopActiveTurn cancels the active Turn, if any.
func (s *Service) StopActiveTurn() (bool, error) {
	return s.eng.StopActiveTurn()
}

// RetryTurn retries the retryable failed tail of a Session.
func (s *Service) RetryTurn(sessionID string) (domain.SessionSnapshot, error) {
	if err := s.eng.RetryTurn(sessionID); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return s.GetSessionSnapshot(sessionID)
}

// SubmitQuestionAnswer records a learner's answer to a pending Question.
func (s *Service) SubmitQuestionAnswer(req domain.QuestionAnswerRequest) (domain.SessionSnapshot, error) {
	if err := s.eng.SubmitQuestionAnswer(req); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return s.GetSessionSnapshot(req.SessionID)
}

// SubmitPracticeThinking records the learner's thinking on an active problem.
func (s *Service) SubmitPracticeThinking(req domain.PracticeThinkingRequest) (domain.SessionSnapshot, error) {
	if err := s.eng.SubmitPracticeThinking(req.SessionID, req.Text, req.ProblemCallID); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return s.GetSessionSnapshot(req.SessionID)
}

// ConcludePracticeProblem records a learner-initiated conclusion.
func (s *Service) ConcludePracticeProblem(req domain.ConcludePracticeRequest) (domain.SessionSnapshot, error) {
	if err := s.eng.ConcludePracticeProblem(req.SessionID, req.Outcome); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return s.GetSessionSnapshot(req.SessionID)
}

// RequestNextPracticeProblem resumes practice after a conclusion.
func (s *Service) RequestNextPracticeProblem(sessionID string) (domain.SessionSnapshot, error) {
	if err := s.eng.RequestNextPracticeProblem(sessionID); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return s.GetSessionSnapshot(sessionID)
}
