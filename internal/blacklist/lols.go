package blacklist

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	DefaultLOLSFullURL     = "https://lols.bot/spam/banlist.json"
	DefaultLOLSDeltaURL    = "https://lols.bot/spam/banlist-1h.json"
	DefaultLOLSScammersURL = "https://lols.bot/scammers.json"
	DefaultLOLSFullTxtURL  = "https://lols.bot/spam/banlist.txt"
	DefaultLOLSDeltaTxtURL = "https://lols.bot/spam/banlist-1h.txt"
	DefaultLOLSScamTxtURL  = "https://lols.bot/scammers.txt"

	lolsSnapshotMagic = "RZBL0001"
)

type lolsState struct {
	banlist  []int64
	scammers []int64
	updated  time.Time
}

// LOLSProvider keeps local sorted []int64 snapshots for lols.bot spam banlist
// and scammers list. Binary search avoids putting ~3.9M IDs into Redis.
type LOLSProvider struct {
	FullURL        string
	DeltaURL       string
	ScammersURL    string
	FullTxtURL     string
	DeltaTxtURL    string
	ScammersTxtURL string
	DataDir        string
	Client         *http.Client
	Log            *slog.Logger

	state atomic.Pointer[lolsState]
}

func NewLOLSProvider(dataDir string, client *http.Client, log *slog.Logger) *LOLSProvider {
	if client == nil {
		client = &http.Client{
			Timeout:       60 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	p := &LOLSProvider{
		FullURL:        DefaultLOLSFullURL,
		DeltaURL:       DefaultLOLSDeltaURL,
		ScammersURL:    DefaultLOLSScammersURL,
		FullTxtURL:     DefaultLOLSFullTxtURL,
		DeltaTxtURL:    DefaultLOLSDeltaTxtURL,
		ScammersTxtURL: DefaultLOLSScamTxtURL,
		DataDir:        dataDir,
		Client:         client,
		Log:            log,
	}
	p.state.Store(&lolsState{})
	return p
}

func (p *LOLSProvider) Name() string { return "lols" }

// Stats returns the current entry counts and last update time.
func (p *LOLSProvider) Stats() (banlistCount, scammersCount int, updated time.Time) {
	st := p.state.Load()
	if st == nil {
		return 0, 0, time.Time{}
	}
	return len(st.banlist), len(st.scammers), st.updated
}

func (p *LOLSProvider) Check(_ context.Context, userID int64) LookupResult {
	res := LookupResult{Source: p.Name(), Level: LevelUnknown}
	st := p.state.Load()
	if st == nil || (len(st.banlist) == 0 && len(st.scammers) == 0) {
		return res
	}
	if _, ok := slices.BinarySearch(st.scammers, userID); ok {
		res.Level = LevelHigh
		res.Reason = "LOLS scammers 骗子库命中"
		return res
	}
	if _, ok := slices.BinarySearch(st.banlist, userID); ok {
		res.Level = LevelMedium
		res.Reason = "LOLS banlist 命中"
		return res
	}
	if len(st.banlist) == 0 {
		return res
	}
	res.Level = LevelClean
	return res
}

// CheckScammer reports whether userID is in the high-confidence scammers list.
func (p *LOLSProvider) CheckScammer(userID int64) bool {
	st := p.state.Load()
	if st == nil || len(st.scammers) == 0 {
		return false
	}
	_, ok := slices.BinarySearch(st.scammers, userID)
	return ok
}

// LoadFromDisk hydrates previously persisted snapshots so restarts have immediate coverage.
func (p *LOLSProvider) LoadFromDisk() error {
	if p.DataDir == "" {
		return nil
	}
	ban, err1 := readSortedFile(filepath.Join(p.DataDir, "banlist.bin"))
	scam, err2 := readSortedFile(filepath.Join(p.DataDir, "scammers.bin"))
	if errors.Is(err1, os.ErrNotExist) && errors.Is(err2, os.ErrNotExist) {
		return nil
	}
	if len(ban) > 0 || len(scam) > 0 {
		p.state.Store(&lolsState{banlist: ban, scammers: scam, updated: time.Now()})
		p.Log.Info("lols snapshot loaded from disk", "banlist", len(ban), "scammers", len(scam))
	}
	if err1 != nil && !errors.Is(err1, os.ErrNotExist) {
		return err1
	}
	if err2 != nil && !errors.Is(err2, os.ErrNotExist) {
		return err2
	}
	return nil
}

// Start launches background refresh: immediate async fetch, hourly delta, daily full & scammers.
func (p *LOLSProvider) Start(ctx context.Context) {
	go func() {
		// Initial async refresh so startup never blocks on network.
		initCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := p.RefreshFull(initCtx); err != nil {
			p.Log.Warn("lols initial full refresh failed, keeping existing snapshot")
		}
		if err := p.RefreshDelta(initCtx); err != nil {
			p.Log.Warn("lols initial delta refresh failed")
		}
		if err := p.RefreshScammers(initCtx); err != nil {
			p.Log.Warn("lols initial scammers refresh failed, keeping existing snapshot")
		}
		cancel()

		deltaTicker := time.NewTicker(1 * time.Hour)
		fullTicker := time.NewTicker(24 * time.Hour)
		defer deltaTicker.Stop()
		defer fullTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-deltaTicker.C:
				c, cancel := context.WithTimeout(ctx, 45*time.Second)
				if err := p.RefreshDelta(c); err != nil {
					p.Log.Warn("lols hourly delta refresh failed")
				}
				cancel()
			case <-fullTicker.C:
				c, cancel := context.WithTimeout(ctx, 2*time.Minute)
				if err := p.RefreshFull(c); err != nil {
					p.Log.Warn("lols daily full refresh failed, keeping existing snapshot")
				}
				if err := p.RefreshScammers(c); err != nil {
					p.Log.Warn("lols daily scammers refresh failed, keeping existing snapshot")
				}
				cancel()
			}
		}
	}()
}

// RefreshFull downloads the full banlist snapshot, atomically replacing the active slice on success.
func (p *LOLSProvider) RefreshFull(ctx context.Context) error {
	ids, err := p.fetchIDList(ctx, p.FullURL, p.FullTxtURL)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("lols full snapshot empty")
	}
	cur := p.state.Load()
	next := &lolsState{banlist: ids, scammers: cur.scammers, updated: time.Now()}
	p.state.Store(next)
	if p.DataDir != "" {
		if err := writeSortedFile(filepath.Join(p.DataDir, "banlist.bin"), ids); err != nil {
			p.Log.Warn("lols banlist snapshot persist failed")
		}
	}
	p.Log.Info("lols full banlist updated", "count", len(ids))
	return nil
}

// RefreshDelta downloads the 1h incremental banlist and merges/deduplicates into the current snapshot.
func (p *LOLSProvider) RefreshDelta(ctx context.Context) error {
	delta, err := p.fetchIDList(ctx, p.DeltaURL, p.DeltaTxtURL)
	if err != nil {
		return err
	}
	if len(delta) == 0 {
		return nil
	}
	cur := p.state.Load()
	merged := MergeSortedIDs(cur.banlist, delta)
	next := &lolsState{banlist: merged, scammers: cur.scammers, updated: time.Now()}
	p.state.Store(next)
	if p.DataDir != "" {
		if err := writeSortedFile(filepath.Join(p.DataDir, "banlist.bin"), merged); err != nil {
			p.Log.Warn("lols delta snapshot persist failed")
		}
	}
	return nil
}

// RefreshScammers downloads the high-confidence scammers snapshot.
func (p *LOLSProvider) RefreshScammers(ctx context.Context) error {
	ids, err := p.fetchScammers(ctx, p.ScammersURL, p.ScammersTxtURL)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("lols scammers snapshot empty")
	}
	cur := p.state.Load()
	next := &lolsState{banlist: cur.banlist, scammers: ids, updated: time.Now()}
	p.state.Store(next)
	if p.DataDir != "" {
		if err := writeSortedFile(filepath.Join(p.DataDir, "scammers.bin"), ids); err != nil {
			p.Log.Warn("lols scammers snapshot persist failed")
		}
	}
	p.Log.Info("lols scammers updated", "count", len(ids))
	return nil
}

// ReplaceSnapshots installs pre-sorted snapshots atomically (useful for tests or offline loads).
func (p *LOLSProvider) ReplaceSnapshots(banlist, scammers []int64) {
	p.state.Store(&lolsState{
		banlist:  sortAndCompact(slices.Clone(banlist)),
		scammers: sortAndCompact(slices.Clone(scammers)),
		updated:  time.Now(),
	})
}

func (p *LOLSProvider) fetchIDList(ctx context.Context, jsonURL, txtURL string) ([]int64, error) {
	if jsonURL != "" {
		ids, err := p.downloadAndParse(ctx, jsonURL, parseIntArrayJSON)
		if err == nil && len(ids) > 0 {
			return sortAndCompact(ids), nil
		}
	}
	if txtURL != "" {
		ids, err := p.downloadAndParse(ctx, txtURL, parseIDLinesTxt)
		if err == nil {
			return sortAndCompact(ids), nil
		}
		return nil, err
	}
	return nil, errors.New("lols id list fetch failed")
}

func (p *LOLSProvider) fetchScammers(ctx context.Context, jsonURL, txtURL string) ([]int64, error) {
	if jsonURL != "" {
		ids, err := p.downloadAndParse(ctx, jsonURL, parseScammersJSON)
		if err == nil && len(ids) > 0 {
			return sortAndCompact(ids), nil
		}
	}
	if txtURL != "" {
		ids, err := p.downloadAndParse(ctx, txtURL, parseIDLinesTxt)
		if err == nil {
			return sortAndCompact(ids), nil
		}
		return nil, err
	}
	return nil, errors.New("lols scammers fetch failed")
}

func (p *LOLSProvider) downloadAndParse(ctx context.Context, targetURL string, parse func(io.Reader) ([]int64, error)) ([]int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("lols http status " + strconv.Itoa(resp.StatusCode))
	}
	// Cap download to 256 MB (banlist.json is already ~125 MB as of Dec 2026).
	return parse(io.LimitReader(resp.Body, 256<<20))
}

func parseIntArrayJSON(r io.Reader) ([]int64, error) {
	dec := json.NewDecoder(bufio.NewReaderSize(r, 64*1024))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return nil, errors.New("expected JSON array")
	}
	var ids []int64
	for dec.More() {
		var id int64
		if err := dec.Decode(&id); err != nil {
			return nil, err
		}
		if id > 0 {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func parseScammersJSON(r io.Reader) ([]int64, error) {
	dec := json.NewDecoder(bufio.NewReaderSize(r, 64*1024))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return nil, errors.New("expected scammers JSON array")
	}
	var ids []int64
	for dec.More() {
		var entry struct {
			UserID int64 `json:"user_id"`
		}
		if err := dec.Decode(&entry); err != nil {
			return nil, err
		}
		if entry.UserID > 0 {
			ids = append(ids, entry.UserID)
		}
	}
	return ids, nil
}

func parseIDLinesTxt(r io.Reader) ([]int64, error) {
	sc := bufio.NewScanner(r)
	var ids []int64
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if id, err := strconv.ParseInt(line, 10, 64); err == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	return ids, sc.Err()
}

func sortAndCompact(ids []int64) []int64 {
	if len(ids) <= 1 {
		return ids
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// MergeSortedIDs merges two sorted, deduplicated ID slices into a sorted, deduplicated slice.
// It checks whether delta adds any unseen ID first to avoid allocating a full copy (~87 MB)
// on hourly refreshes when no new IDs appeared, and uses an O(N+M) two-pointer merge.
func MergeSortedIDs(base, delta []int64) []int64 {
	if len(delta) == 0 {
		return base
	}
	if len(base) == 0 {
		return sortAndCompact(slices.Clone(delta))
	}
	if !slices.IsSorted(delta) {
		delta = sortAndCompact(slices.Clone(delta))
	}
	newCount := 0
	for i, prev := 0, int64(0); i < len(delta); i++ {
		id := delta[i]
		if id <= 0 || (i > 0 && id == prev) {
			continue
		}
		prev = id
		if _, ok := slices.BinarySearch(base, id); !ok {
			newCount++
		}
	}
	if newCount == 0 {
		return base
	}
	merged := make([]int64, 0, len(base)+newCount)
	i, j := 0, 0
	for i < len(base) && j < len(delta) {
		a, b := base[i], delta[j]
		if b <= 0 {
			j++
			continue
		}
		switch {
		case a < b:
			if len(merged) == 0 || merged[len(merged)-1] != a {
				merged = append(merged, a)
			}
			i++
		case b < a:
			if len(merged) == 0 || merged[len(merged)-1] != b {
				merged = append(merged, b)
			}
			j++
		default:
			if len(merged) == 0 || merged[len(merged)-1] != a {
				merged = append(merged, a)
			}
			i++
			j++
		}
	}
	for ; i < len(base); i++ {
		if len(merged) == 0 || merged[len(merged)-1] != base[i] {
			merged = append(merged, base[i])
		}
	}
	for ; j < len(delta); j++ {
		if delta[j] > 0 && (len(merged) == 0 || merged[len(merged)-1] != delta[j]) {
			merged = append(merged, delta[j])
		}
	}
	return merged
}

func writeSortedFile(path string, ids []int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 64*1024)
	if _, err := bw.WriteString(lolsSnapshotMagic); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	var hdr [8]byte
	binary.LittleEndian.PutUint64(hdr[:], uint64(len(ids)))
	if _, err := bw.Write(hdr[:]); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	var buf [8]byte
	for _, id := range ids {
		binary.LittleEndian.PutUint64(buf[:], uint64(id))
		if _, err := bw.Write(buf[:]); err != nil {
			f.Close()
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := bw.Flush(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func readSortedFile(path string) ([]int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 64*1024)
	var magic [8]byte
	if _, err := io.ReadFull(br, magic[:]); err != nil {
		return nil, err
	}
	if !bytes.Equal(magic[:], []byte(lolsSnapshotMagic)) {
		return nil, errors.New("invalid lols snapshot header")
	}
	var hdr [8]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		return nil, err
	}
	count := binary.LittleEndian.Uint64(hdr[:])
	if count > 50_000_000 {
		return nil, errors.New("lols snapshot exceeds safety cap")
	}
	ids := make([]int64, count)
	var buf [8]byte
	for i := uint64(0); i < count; i++ {
		if _, err := io.ReadFull(br, buf[:]); err != nil {
			return nil, err
		}
		ids[i] = int64(binary.LittleEndian.Uint64(buf[:]))
	}
	return sortAndCompact(ids), nil
}
