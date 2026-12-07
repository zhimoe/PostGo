package store

import (
	"cmp"
	"encoding/binary"
	"errors"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"

	"postgo/internal/model"
)

type indexedHistory struct {
	sequence uint64
	summary  model.HistoryEntry
	search   string
}

type historyIndex struct {
	ordered []indexedHistory
	byID    map[string][]uint64
	grams   map[[3]byte]map[uint64]struct{}
	long    map[uint64]struct{}
}

const maxIndexedSearchText = 4096

func trigrams(text string) iter.Seq[[3]byte] {
	return func(yield func([3]byte) bool) {
		for i := range len(text) - 2 {
			if !yield([3]byte{text[i], text[i+1], text[i+2]}) {
				return
			}
		}
	}
}

func (idx *historyIndex) push(sequence uint64, summary model.HistoryEntry) {
	if idx.byID == nil {
		idx.byID = make(map[string][]uint64)
	}
	idx.byID[summary.ID] = append(idx.byID[summary.ID], sequence)
	search := strings.ToLower(summary.Request.Name + " " + summary.Request.Method + " " + summary.Request.URL + " " + summary.Error + " " + responseStatus(summary))
	idx.ordered = append(idx.ordered, indexedHistory{sequence, summary, search})
	if len(search) > maxIndexedSearchText {
		if idx.long == nil {
			idx.long = make(map[uint64]struct{})
		}
		idx.long[sequence] = struct{}{}
		return
	}
	if idx.grams == nil {
		idx.grams = make(map[[3]byte]map[uint64]struct{})
	}
	for gram := range trigrams(search) {
		posting := idx.grams[gram]
		if posting == nil {
			posting = make(map[uint64]struct{})
			idx.grams[gram] = posting
		}
		posting[sequence] = struct{}{}
	}
}

func (idx *historyIndex) remove(row indexedHistory) {
	sequences := idx.byID[row.summary.ID]
	index, found := slices.BinarySearch(sequences, row.sequence)
	if found {
		sequences = slices.Delete(sequences, index, index+1)
	}
	if len(sequences) == 0 {
		delete(idx.byID, row.summary.ID)
	} else {
		idx.byID[row.summary.ID] = sequences
	}
	if len(row.search) > maxIndexedSearchText {
		delete(idx.long, row.sequence)
		return
	}
	for gram := range trigrams(row.search) {
		posting := idx.grams[gram]
		delete(posting, row.sequence)
		if len(posting) == 0 {
			delete(idx.grams, gram)
		}
	}
}

func (idx *historyIndex) trim(limit int) {
	count := max(0, len(idx.ordered)-limit)
	for _, row := range idx.ordered[:count] {
		idx.remove(row)
	}
	clear(idx.ordered[:count])
	idx.ordered = idx.ordered[count:]
}

func (idx *historyIndex) matches(search string) iter.Seq[indexedHistory] {
	return func(yield func(indexedHistory) bool) {
		if len(search) < 3 {
			for _, row := range slices.Backward(idx.ordered) {
				if strings.Contains(row.search, search) && !yield(row) {
					return
				}
			}
			return
		}
		var candidates map[uint64]struct{}
		minimum := len(idx.ordered) + 1
		for gram := range trigrams(search) {
			posting := idx.grams[gram]
			if len(posting) < minimum {
				candidates, minimum = posting, len(posting)
			}
			if minimum == 0 {
				break
			}
		}
		sequences := slices.AppendSeq(slices.Collect(maps.Keys(candidates)), maps.Keys(idx.long))
		slices.Sort(sequences)
		for _, sequence := range slices.Backward(sequences) {
			i, found := slices.BinarySearchFunc(idx.ordered, sequence, func(row indexedHistory, seq uint64) int {
				return cmp.Compare(row.sequence, seq)
			})
			if found && strings.Contains(idx.ordered[i].search, search) && !yield(idx.ordered[i]) {
				return
			}
		}
	}
}

func (s *Store) loadHistoryIndex(tx *bolt.Tx) (historyIndex, error) {
	var index historyIndex
	err := tx.Bucket(summaryBucket).ForEach(func(key, raw []byte) error {
		if len(key) != 8 || raw == nil {
			return errors.New("历史索引无效")
		}
		var summary model.HistoryEntry
		if err := s.decode(summaryBucket, key, raw, &summary); err != nil {
			return err
		}
		index.push(binary.BigEndian.Uint64(key), summary)
		return nil
	})
	return index, err
}

// AddHistory appends one record and trims the retained history in one transaction.
func (s *Store) AddHistory(entry model.HistoryEntry) error {
	model.RedactHistory(&entry)
	s.mu.Lock()
	defer s.mu.Unlock()
	var sequence uint64
	if err := s.db.Update(func(tx *bolt.Tx) error {
		var err error
		sequence, err = s.insertHistory(tx, entry)
		if err != nil {
			return err
		}
		return pruneHistory(tx, s.data.Settings.MaxHistory)
	}); err != nil {
		return err
	}
	s.history.push(sequence, summaryFor(entry))
	s.history.trim(s.data.Settings.MaxHistory)
	return nil
}

func (s *Store) insertHistory(tx *bolt.Tx, entry model.HistoryEntry) (uint64, error) {
	bucket := tx.Bucket(historyBucket)
	sequence, err := bucket.NextSequence()
	if err != nil {
		return 0, err
	}
	key := binary.BigEndian.AppendUint64(nil, sequence)
	if err := s.put(tx, historyBucket, key, entry); err != nil {
		return 0, err
	}
	return sequence, s.put(tx, summaryBucket, key, summaryFor(entry))
}

func summaryFor(entry model.HistoryEntry) model.HistoryEntry {
	summary := model.HistoryEntry{
		ID: entry.ID, At: entry.At, Error: entry.Error, Source: entry.Source,
		Request: model.Request{Name: entry.Request.Name, Method: entry.Request.Method, URL: entry.Request.URL},
	}
	if entry.Response != nil {
		summary.Response = &model.Response{Status: entry.Response.Status, DurationMs: entry.Response.DurationMs, Size: entry.Response.Size}
	}
	return summary
}

func pruneHistory(tx *bolt.Tx, max int) error {
	bucket := tx.Bucket(historyBucket)
	remove := bucket.Stats().KeyN - max
	cursor := bucket.Cursor()
	for key, _ := cursor.First(); key != nil && remove > 0; key, _ = cursor.First() {
		if err := tx.Bucket(summaryBucket).Delete(key); err != nil {
			return err
		}
		if err := cursor.Delete(); err != nil {
			return err
		}
		remove--
	}
	return nil
}

// HistoryPage returns newest-first results and the total matching count.
func (s *Store) HistoryPage(offset, limit int, search string, summaries bool) ([]model.HistoryEntry, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.historyPage(offset, limit, search, summaries)
}

func (s *Store) historyPage(offset, limit int, search string, summaries bool) ([]model.HistoryEntry, int, error) {
	results := []model.HistoryEntry{}
	total := 0
	if limit < 0 {
		limit = 0
	}
	if offset < 0 {
		offset = 0
	}
	search = strings.ToLower(strings.TrimSpace(search))
	collect := func(tx *bolt.Tx) error {
		if search == "" {
			total = len(s.history.ordered)
		}
		matched := 0
		for row := range s.history.matches(search) {
			if search == "" && len(results) == limit {
				break
			}
			if search != "" {
				total++
			}
			matched++
			if matched <= offset || len(results) == limit {
				continue
			}
			entry := row.summary
			if summaries {
				entry.Response = model.CloneResponse(entry.Response)
			} else {
				key := binary.BigEndian.AppendUint64(nil, row.sequence)
				entry = model.HistoryEntry{}
				if err := s.decode(historyBucket, key, tx.Bucket(historyBucket).Get(key), &entry); err != nil {
					return err
				}
			}
			results = append(results, entry)
		}
		return nil
	}
	if summaries {
		return results, total, collect(nil)
	}
	err := s.db.View(collect)
	return results, total, err
}

func (s *Store) HistoryEntry(id string) (entry model.HistoryEntry, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	key, err := s.history.key(id)
	if err != nil {
		return entry, err
	}
	err = s.db.View(func(tx *bolt.Tx) error {
		return s.decode(historyBucket, key, tx.Bucket(historyBucket).Get(key), &entry)
	})
	return
}

func (idx *historyIndex) key(id string) ([]byte, error) {
	if matches := idx.byID[id]; len(matches) > 0 {
		return binary.BigEndian.AppendUint64(nil, matches[len(matches)-1]), nil
	}
	return nil, errors.New("历史记录不存在")
}

func (s *Store) DeleteHistory(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, err := s.history.key(id)
	if err != nil {
		return err
	}
	if err := s.db.Update(func(tx *bolt.Tx) error {
		if err := tx.Bucket(historyBucket).Delete(key); err != nil {
			return err
		}
		return tx.Bucket(summaryBucket).Delete(key)
	}); err != nil {
		return err
	}
	seq := binary.BigEndian.Uint64(key)
	s.history.ordered = slices.DeleteFunc(s.history.ordered, func(row indexedHistory) bool {
		if row.sequence != seq {
			return false
		}
		s.history.remove(row)
		return true
	})
	return nil
}

func (s *Store) ClearHistory() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.db.Update(func(tx *bolt.Tx) error {
		return pruneHistory(tx, 0)
	}); err != nil {
		return err
	}
	s.history = historyIndex{}
	return nil
}

func responseStatus(entry model.HistoryEntry) string {
	if entry.Response == nil {
		return ""
	}
	return strconv.Itoa(entry.Response.Status)
}
