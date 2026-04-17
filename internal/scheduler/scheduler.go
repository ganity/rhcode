package scheduler

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user/rhcode/internal/core"
	"github.com/user/rhcode/internal/session"
	"github.com/user/rhcode/internal/store"
)

// Scheduler manages scheduled tasks that automatically launch coding sessions.
type Scheduler struct {
	mu      sync.RWMutex
	store   store.Store
	sessMgr *session.Manager
	stopCh  chan struct{}
	// tickInterval controls how often the scheduler checks for due tasks.
	tickInterval time.Duration
}

// Config holds scheduler configuration.
type Config struct {
	Store        store.Store
	SessMgr      *session.Manager
	TickInterval time.Duration // defaults to 1 minute
}

// NewScheduler creates a new scheduler.
func NewScheduler(cfg Config) *Scheduler {
	tick := cfg.TickInterval
	if tick <= 0 {
		tick = 1 * time.Minute
	}
	return &Scheduler{
		store:        cfg.Store,
		sessMgr:      cfg.SessMgr,
		stopCh:       make(chan struct{}),
		tickInterval: tick,
	}
}

// Start begins the scheduler's tick loop.
func (sc *Scheduler) Start() {
	go sc.run()
	log.Println("[Scheduler] Started with tick interval:", sc.tickInterval)
}

// Stop terminates the scheduler.
func (sc *Scheduler) Stop() {
	close(sc.stopCh)
}

// run is the main scheduler loop.
func (sc *Scheduler) run() {
	ticker := time.NewTicker(sc.tickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-sc.stopCh:
			return
		case <-ticker.C:
			sc.tick()
		}
	}
}

// tick checks all enabled schedules and fires any that are due.
func (sc *Scheduler) tick() {
	schedules, err := sc.store.ListSchedules()
	if err != nil {
		log.Printf("[Scheduler] Error listing schedules: %v", err)
		return
	}

	now := time.Now().Unix()

	for _, sched := range schedules {
		if !sched.Enabled {
			continue
		}

		// Check if the schedule is due
		if sched.NextRunAt != nil && *sched.NextRunAt <= now {
			go sc.fire(sched)
		}
	}
}

// fire executes a scheduled task by creating a new session and sending the prompt.
func (sc *Scheduler) fire(sched *core.Schedule) {
	log.Printf("[Scheduler] Firing schedule '%s' (%s)", sched.Name, sched.ID)

	// Create a session for this scheduled task
	sessName := fmt.Sprintf("cron:%s", sched.Name)
	sess, err := sc.sessMgr.CreateSession(sessName, sched.AgentType, sched.Workspace)
	if err != nil {
		log.Printf("[Scheduler] Failed to create session for schedule %s: %v", sched.ID, err)
		return
	}

	// Send the prompt
	if sched.Prompt != "" {
		if err := sc.sessMgr.SendInput(sess.ID, sched.Prompt+"\n"); err != nil {
			log.Printf("[Scheduler] Failed to send prompt for schedule %s: %v", sched.ID, err)
		}
	}

	// Update last run and compute next run
	now := time.Now().Unix()
	nextRun := computeNextRun(sched.CronExpr, time.Now())
	var nextRunUnix int64
	if nextRun != nil {
		nextRunUnix = nextRun.Unix()
	}

	if err := sc.store.UpdateScheduleLastRun(sched.ID, now, nextRunUnix); err != nil {
		log.Printf("[Scheduler] Failed to update schedule %s: %v", sched.ID, err)
	}
}

// computeNextRun calculates the next fire time from a cron expression.
// Supports a simplified subset: "min hour dom month dow"
// For MVP, we support: "@hourly", "@daily", "@weekly", and basic 5-field cron.
func computeNextRun(cronExpr string, from time.Time) *time.Time {
	expr := strings.TrimSpace(cronExpr)

	switch expr {
	case "@hourly":
		next := from.Truncate(time.Hour).Add(time.Hour)
		return &next
	case "@daily":
		next := time.Date(from.Year(), from.Month(), from.Day()+1, 0, 0, 0, 0, from.Location())
		return &next
	case "@weekly":
		daysUntilMonday := (8 - int(from.Weekday())) % 7
		if daysUntilMonday == 0 {
			daysUntilMonday = 7
		}
		next := time.Date(from.Year(), from.Month(), from.Day()+daysUntilMonday, 0, 0, 0, 0, from.Location())
		return &next
	}

	// Parse 5-field cron: min hour dom month dow
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil
	}

	// Simple next-run calculation: find the next minute that matches all fields
	// For MVP, we only handle exact values and "*"
	minute := parseCronField(fields[0], 0, 59)
	hour := parseCronField(fields[1], 0, 23)

	// Start from the next minute
	candidate := from.Truncate(time.Minute).Add(time.Minute)

	// Search up to 7 days ahead
	deadline := candidate.Add(7 * 24 * time.Hour)
	for candidate.Before(deadline) {
		if matchesCronTime(candidate, minute, hour) {
			return &candidate
		}
		candidate = candidate.Add(time.Minute)
	}

	return nil
}

// parseCronField parses a single cron field and returns a set of valid values.
// Supports "*", "5", "1,3,5", and "1-5".
func parseCronField(field string, min, max int) map[int]bool {
	values := make(map[int]bool)

	if field == "*" {
		for i := min; i <= max; i++ {
			values[i] = true
		}
		return values
	}

	for _, part := range strings.Split(field, ",") {
		if strings.Contains(part, "-") {
			rangeParts := strings.SplitN(part, "-", 2)
			start, err1 := strconv.Atoi(rangeParts[0])
			end, err2 := strconv.Atoi(rangeParts[1])
			if err1 != nil || err2 != nil {
				continue
			}
			for i := start; i <= end; i++ {
				values[i] = true
			}
		} else {
			v, err := strconv.Atoi(part)
			if err == nil {
				values[v] = true
			}
		}
	}

	return values
}

// matchesCronTime checks if a time matches the given minute and hour sets.
func matchesCronTime(t time.Time, minutes, hours map[int]bool) bool {
	return minutes[t.Minute()] && hours[t.Hour()]
}
