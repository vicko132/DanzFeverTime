package main

type counterDecision struct {
	Current    int64
	QueueCount int
	StartNow   bool
}

func applyDonationCounter(current, target, increment int64, feverRunning bool, queueCount, maxQueue int) counterDecision {
	if current < 0 {
		current = 0
	}
	if target < 1 || increment <= 0 {
		return counterDecision{Current: current, QueueCount: queueCount}
	}
	const maxSafe = int64(1_000_000_000_000)
	if current > maxSafe-increment {
		current = maxSafe
	} else {
		current += increment
	}

	decision := counterDecision{Current: current, QueueCount: queueCount}
	if current < target {
		return decision
	}

	// 한 후원 이벤트는 피버타임을 최대 한 번만 시작하거나 한 칸만 예약한다.
	if !feverRunning {
		decision.Current = current - target
		decision.StartNow = true
		return decision
	}
	if queueCount < maxQueue {
		decision.Current = current - target
		decision.QueueCount = queueCount + 1
	}
	return decision
}
