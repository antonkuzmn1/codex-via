package bot

import (
	"slices"
	"time"
)

const (
	sharePrefix = "reply:"
	recentLimit = 5
)

func (b *Service) savedReplies(userID int64, shareID string, exact bool) ([]InlineResult, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()
	var entries []cachedResult
	for key, entry := range b.results {
		if key.userID != userID || entry.id == "" || !now.Before(entry.expires) {
			continue
		}
		if exact {
			if entry.id == shareID {
				return []InlineResult{{ID: entry.id, Text: entry.text}}, false
			}
			continue
		}
		entries = append(entries, entry)
	}
	slices.SortFunc(entries, func(a, b cachedResult) int {
		return b.expires.Compare(a.expires)
	})
	limit := min(len(entries), recentLimit)
	results := make([]InlineResult, 0, limit)
	for _, entry := range entries[:limit] {
		results = append(results, InlineResult{ID: entry.id, Text: entry.text})
	}
	return results, len(results) == 0 && b.needsStart[userID]
}

func (b *Service) cacheResult(key resultKey, current *job, text string, fallback bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()
	expires := current.finishedAt.Add(resultTTL)
	if !now.Before(expires) {
		return false
	}
	if entry, exists := b.results[key]; exists && entry.expires.Equal(expires) && entry.fallback {
		return true
	}

	var oldestKey resultKey
	oldestTime := now.Add(resultTTL)
	for existing, entry := range b.results {
		if !now.Before(entry.expires) {
			delete(b.results, existing)
		} else if entry.expires.Before(oldestTime) {
			oldestKey, oldestTime = existing, entry.expires
		}
	}
	if _, exists := b.results[key]; !exists && len(b.results) >= maxCachedResults {
		delete(b.results, oldestKey)
	}
	entry := cachedResult{text: text, id: current.replyID, expires: expires, fallback: fallback}
	if text != current.result {
		entry.id = ""
	}
	b.results[key] = entry
	return true
}
