// SPDX-License-Identifier: GPL-2.0-or-later

package core

import "slices"

// outcome is why a prompt ended (design section 8, "outcomes"), with the
// timer that drops it after OutcomeTTL.
type outcome struct {
	Outcome

	token uint64
}

// addOutcome records why a prompt ended. Only the newest OutcomesLimit are
// kept; each goes after OutcomeTTL.
func (m *Machine) addOutcome(o Outcome) {
	limit := m.cfg.OutcomesLimit
	if limit <= 0 {
		return
	}

	if len(m.outcomes) >= limit {
		m.emit(CancelTimer{Token: m.outcomes[0].token})
		m.outcomes = slices.Delete(m.outcomes, 0, 1)
	}

	e := outcome{Outcome: o, token: m.newToken()}
	m.outcomes = append(m.outcomes, e)
	m.emit(ScheduleTimer{Token: e.token, After: m.cfg.OutcomeTTL})
	m.touch()
}

// expireOutcome drops the outcome whose lifetime timer fired. It reports
// whether token was such a timer.
func (m *Machine) expireOutcome(token uint64) bool {
	i := slices.IndexFunc(m.outcomes, func(o outcome) bool { return o.token == token })
	if i < 0 {
		return false
	}

	m.outcomes = slices.Delete(m.outcomes, i, i+1)
	m.touch()

	return true
}

// recentOutcomes lists the outcomes, oldest first: the widget takes the last
// of a key's outcomes with the latest time as the one that counts.
func (m *Machine) recentOutcomes() []Outcome {
	out := make([]Outcome, 0, len(m.outcomes))
	for _, o := range m.outcomes {
		out = append(out, o.Outcome)
	}

	return out
}
