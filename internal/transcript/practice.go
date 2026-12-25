package transcript

import (
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

// practiceTracker folds clean problem poses, clean conclusions and dismissal
// markers into the historical practice cards. Cards are pointers stored on
// their transcript entries, so a later conclusion updates the card in place.
type practiceTracker struct {
	active    *domain.PracticeCard
	byCallID  map[string]*domain.PracticeCard
	solutions map[*domain.PracticeCard]string
}

func newPracticeTracker() *practiceTracker {
	return &practiceTracker{
		byCallID:  make(map[string]*domain.PracticeCard),
		solutions: make(map[*domain.PracticeCard]string),
	}
}

func (p *practiceTracker) pose(callID, statement, solution string) *domain.PracticeCard {
	card := &domain.PracticeCard{
		ProblemCallID: callID,
		Statement:     statement,
	}
	p.byCallID[callID] = card
	p.solutions[card] = solution
	p.active = card
	return card
}

func (p *practiceTracker) conclude(problemCallID, outcome string) {
	card := p.active
	if problemCallID != "" {
		if target, ok := p.byCallID[problemCallID]; ok {
			card = target
		}
	}
	if card == nil {
		return
	}
	card.Concluded = true
	if outcome != "" {
		card.Outcome = outcome
	}
	card.ModelSolution = p.solutions[card]
	if p.active == card {
		p.active = nil
	}
}

func (p *practiceTracker) dismiss(problemCallID string) {
	if problemCallID == "" {
		return
	}
	card, ok := p.byCallID[problemCallID]
	if !ok {
		return
	}
	card.Concluded = true
	card.Outcome = "dismissed"
	card.ModelSolution = p.solutions[card]
	if p.active == card {
		p.active = nil
	}
}

func outcomeForConclude(args map[string]any, result *domain.LhMessage) (outcome, problemCallID string) {
	if result != nil {
		details := markerDetailsMap(*result)
		if details != nil {
			if value, ok := details["outcome"].(string); ok {
				outcome = strings.TrimSpace(value)
			}
			if value, ok := details["problemCallId"].(string); ok {
				problemCallID = strings.TrimSpace(value)
			}
		}
	}
	if outcome == "" {
		outcome = strings.TrimSpace(stringArgument(args, "outcome"))
	}
	return outcome, problemCallID
}

func practiceThinkingText(m domain.LhMessage) string {
	if details := markerDetailsMap(m); details != nil {
		if value, ok := details["text"]; ok {
			if text, ok := value.(string); ok {
				return text
			}
		}
	}
	content := markerText(m)
	prefix := agent.THINKING_LABEL + ":\n"
	if strings.HasPrefix(content, prefix) {
		return strings.TrimPrefix(content, prefix)
	}
	return content
}
