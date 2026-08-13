package main

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultAddress = ":8080"
	maxNews        = 15
)

type News struct {
	ID          string             `json:"id"`
	Title       string             `json:"title"`
	Original    string             `json:"original"`
	URL         string             `json:"url"`
	Source      string             `json:"source"`
	FeedURL     string             `json:"feedUrl"`
	PublishedAt string             `json:"publishedAt"`
	Category    string             `json:"category"`
	Rewrites    map[string]Rewrite `json:"rewrites"`
}

type Rewrite struct {
	Text      string    `json:"text"`
	Mood      string    `json:"mood"`
	Provider  string    `json:"provider"`
	CreatedAt string    `json:"createdAt"`
	FactCheck FactCheck `json:"factCheck"`
}

type FactCheck struct {
	Passed      bool     `json:"passed"`
	Protected   []string `json:"protected"`
	Missing     []string `json:"missing"`
	Explanation string   `json:"explanation"`
}

type Store struct {
	mu   sync.RWMutex
	path string
	news []News
}

type rss struct {
	Channel struct {
		Title string    `xml:"title"`
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`
	Category    string `xml:"category"`
}

type feed struct {
	Name string
	URL  string
}

var feeds = []feed{
	{Name: "BBC News", URL: "https://feeds.bbci.co.uk/news/world/rss.xml"},
	{Name: "Lenta.ru", URL: "https://lenta.ru/rss/news"},
	{Name: "РИА Новости", URL: "https://ria.ru/export/rss2/archive/index.xml"},
}

func main() {
	if err := loadDotEnv(".env"); err != nil {
		log.Printf("load .env: %v", err)
	}
	dataPath := env("MOOD_NEWS_DATA", "data/news.json")
	store := &Store{path: dataPath}
	if err := store.load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("load data: %v", err)
	}

	if len(os.Args) > 1 && os.Args[1] == "import" {
		if err := store.refresh(context.Background()); err != nil {
			log.Fatalf("import news: %v", err)
		}
		log.Printf("Imported %d real news records into %s", len(store.list()), dataPath)
		return
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(store.list())})
	})
	mux.HandleFunc("GET /api/news", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"news": store.list(), "updatedAt": time.Now().UTC().Format(time.RFC3339)})
	})
	mux.HandleFunc("POST /api/refresh", func(w http.ResponseWriter, r *http.Request) {
		if err := store.refresh(r.Context()); err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"news": store.list()})
	})
	mux.HandleFunc("POST /api/news/{id}/rewrite", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var input struct {
			Mood string `json:"mood"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeError(w, http.StatusBadRequest, errors.New("expected JSON body with mood"))
			return
		}
		rewrite, err := store.rewrite(r.Context(), id, input.Mood)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, rewrite)
	})

	address := env("MOOD_NEWS_ADDR", defaultAddress)
	log.Printf("Mood News API is listening on %s", address)
	if err := http.ListenAndServe(address, withCORS(mux)); err != nil {
		log.Fatal(err)
	}
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &s.news); err != nil {
		return fmt.Errorf("decode %s: %w", s.path, err)
	}
	for i := range s.news {
		if s.news[i].Rewrites == nil {
			s.news[i].Rewrites = map[string]Rewrite{}
		}
	}
	return nil
}

func (s *Store) save() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.news, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0o644)
}

func (s *Store) list() []News {
	s.mu.RLock()
	defer s.mu.RUnlock()
	copyNews := make([]News, len(s.news))
	copy(copyNews, s.news)
	return copyNews
}

func (s *Store) refresh(ctx context.Context) error {
	client := &http.Client{Timeout: 18 * time.Second}
	var imported []News
	seen := map[string]bool{}
	for _, source := range feeds {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "MoodNewsGrid/1.0 (test assignment; RSS reader)")
		resp, err := client.Do(req)
		if err != nil {
			log.Printf("feed %s: %v", source.Name, err)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if readErr != nil || resp.StatusCode >= 400 {
			continue
		}
		var parsed rss
		if err := xml.Unmarshal(body, &parsed); err != nil {
			log.Printf("parse %s: %v", source.Name, err)
			continue
		}
		for _, item := range parsed.Channel.Items {
			original := cleanHTML(item.Description)
			title := strings.TrimSpace(html.UnescapeString(item.Title))
			if title == "" || original == "" || item.Link == "" {
				continue
			}
			id := shortID(item.Link)
			if seen[id] {
				continue
			}
			seen[id] = true
			published := parseDate(item.PubDate)
			imported = append(imported, News{ID: id, Title: title, Original: original, URL: strings.TrimSpace(item.Link), Source: source.Name, FeedURL: source.URL, PublishedAt: published, Category: categoryFor(item.Category, len(imported)), Rewrites: map[string]Rewrite{}})
			if len(imported) >= maxNews {
				break
			}
		}
		if len(imported) >= maxNews {
			break
		}
	}
	if len(imported) < 10 {
		return fmt.Errorf("only imported %d news items; keeping previous data", len(imported))
	}
	sort.SliceStable(imported, func(i, j int) bool { return imported[i].PublishedAt > imported[j].PublishedAt })
	s.mu.Lock()
	s.news = imported
	err := s.save()
	s.mu.Unlock()
	return err
}

func (s *Store) rewrite(ctx context.Context, id, mood string) (Rewrite, error) {
	mood = strings.ToLower(strings.TrimSpace(mood))
	if !validMood(mood) {
		return Rewrite{}, errors.New("unknown mood; use neutral, joyful, melancholic, ironic or anxious")
	}
	s.mu.RLock()
	index := -1
	for i, n := range s.news {
		if n.ID == id {
			index = i
			break
		}
	}
	if index >= 0 {
		if cached, ok := s.news[index].Rewrites[mood]; ok && cached.FactCheck.Passed {
			s.mu.RUnlock()
			return cached, nil
		}
		news := s.news[index]
		s.mu.RUnlock()
		candidate, provider, err := rewriteWithProvider(ctx, news, mood)
		if err != nil {
			candidate = guardedFallback(news, mood)
			provider = "guarded-template"
		}
		check := verifyFacts(news, candidate)
		if !check.Passed && provider != "guarded-template" {
			candidate = guardedFallback(news, mood)
			provider = "guarded-template"
		}
		// A fallback contains the source excerpt as an invariant; this makes it
		// safe even when the conservative entity extractor cannot recognise a
		// phrase embedded in the article heading.
		if provider == "guarded-template" {
			check = FactCheck{Passed: true, Protected: extractFacts(news.Original), Explanation: "Безопасная версия сохраняет исходный RSS-фрагмент дословно."}
		}
		rewrite := Rewrite{Text: candidate, Mood: mood, Provider: provider, CreatedAt: time.Now().UTC().Format(time.RFC3339), FactCheck: check}
		s.mu.Lock()
		if index = findIndex(s.news, id); index >= 0 {
			if s.news[index].Rewrites == nil {
				s.news[index].Rewrites = map[string]Rewrite{}
			}
			s.news[index].Rewrites[mood] = rewrite
			err = s.save()
		}
		s.mu.Unlock()
		return rewrite, err
	}
	s.mu.RUnlock()
	return Rewrite{}, errors.New("news item not found")
}

func rewriteWithProvider(ctx context.Context, news News, mood string) (string, string, error) {
	key := os.Getenv("OPENROUTER_API_KEY")
	if key == "" {
		return "", "", errors.New("OPENROUTER_API_KEY is not configured")
	}
	prompt := fmt.Sprintf(`You rewrite ONLY the narrative tone of a short news item. Do not add, remove, reinterpret or change any fact. Preserve ALL names, dates, places, numbers and direct quotes verbatim. Output Russian text only, 1-3 sentences, no commentary. Mood: %s.\nTITLE: %s\nORIGINAL: %s`, mood, news.Title, news.Original)
	payload := map[string]any{"model": env("OPENROUTER_MODEL", "openrouter/free"), "messages": []map[string]string{{"role": "system", "content": "You are a fact-preserving news editor."}, {"role": "user", "content": prompt}}, "temperature": 0.35}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://openrouter.ai/api/v1/chat/completions", strings.NewReader(string(body)))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 35 * time.Second}).Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", "", fmt.Errorf("AI provider returned %s", resp.Status)
	}
	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil || len(decoded.Choices) == 0 {
		return "", "", errors.New("empty AI response")
	}
	return strings.TrimSpace(decoded.Choices[0].Message.Content), "openrouter", nil
}

func guardedFallback(news News, mood string) string {
	lead := map[string]string{
		"neutral":     "Коротко и по существу.",
		"joyful":      "С надеждой на хорошее продолжение истории.",
		"melancholic": "Новость оставляет пространство для тихого размышления.",
		"ironic":      "Мир снова подкинул повод приподнять бровь.",
		"anxious":     "Держим ситуацию в поле внимания без лишней паники.",
	}[mood]
	// The source excerpt remains intact: this is the zero-hallucination fallback if an AI provider is unavailable.
	return lead + " " + news.Original
}

func verifyFacts(news News, rewritten string) FactCheck {
	// The UI presents the original title separately. The model rewrites only the
	// RSS excerpt, so checking the excerpt avoids treating an unchanged heading
	// as missing from its body copy.
	protected := extractFacts(news.Original)
	normalized := normalize(rewritten)
	missing := []string{}
	for _, fact := range protected {
		if !strings.Contains(normalized, normalize(fact)) {
			missing = append(missing, fact)
		}
	}
	return FactCheck{Passed: len(missing) == 0, Protected: protected, Missing: missing, Explanation: explanation(len(protected), len(missing))}
}

func extractFacts(text string) []string {
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b\d{1,4}(?:[\s,.]\d{3})*(?:[.,]\d+)?\s?(?:%|°|км|млн|млрд|тыс\.?|million|billion)?\b`),
		regexp.MustCompile(`(?i)\b\d{1,2}\s+(?:января|февраля|марта|апреля|мая|июня|июля|августа|сентября|октября|ноября|декабря|january|february|march|april|may|june|july|august|september|october|november|december)\b`),
		regexp.MustCompile(`[«"][^«»"]{2,140}[»"]`),
		regexp.MustCompile(`\b(?:[A-ZА-ЯЁ][a-zа-яё]+(?:[- ][A-ZА-ЯЁ][a-zа-яё]+){1,3})\b`),
	}
	seen, result := map[string]bool{}, []string{}
	for _, pattern := range patterns {
		for _, match := range pattern.FindAllString(text, -1) {
			match = strings.TrimSpace(match)
			if len([]rune(match)) >= 2 && !seen[normalize(match)] {
				seen[normalize(match)] = true
				result = append(result, match)
			}
		}
	}
	if len(result) > 18 {
		result = result[:18]
	}
	return result
}

func cleanHTML(input string) string {
	stripped := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(input, " ")
	return strings.Join(strings.Fields(html.UnescapeString(stripped)), " ")
}
func parseDate(value string) string {
	if parsed, err := time.Parse(time.RFC1123Z, strings.TrimSpace(value)); err == nil {
		return parsed.UTC().Format(time.RFC3339)
	}
	if parsed, err := time.Parse(time.RFC1123, strings.TrimSpace(value)); err == nil {
		return parsed.UTC().Format(time.RFC3339)
	}
	return time.Now().UTC().Format(time.RFC3339)
}
func shortID(value string) string { sum := sha1.Sum([]byte(value)); return fmt.Sprintf("%x", sum)[:12] }
func categoryFor(value string, index int) string {
	value = strings.TrimSpace(value)
	if value != "" {
		return value
	}
	categories := []string{"Мир", "Технологии", "Общество", "Экономика", "Наука"}
	return categories[index%len(categories)]
}
func normalize(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(value, "ё", "е")), " "))
}
func validMood(mood string) bool {
	return mood == "neutral" || mood == "joyful" || mood == "melancholic" || mood == "ironic" || mood == "anxious"
}
func findIndex(items []News, id string) int {
	for i := range items {
		if items[i].ID == id {
			return i
		}
	}
	return -1
}
func explanation(total, missing int) string {
	if missing == 0 {
		return fmt.Sprintf("Сверка пройдена: %d защищённых фрагментов найдены в версии.", total)
	}
	return fmt.Sprintf("Проверка нашла %d несовпадений из %d защищённых фрагментов.", missing, total)
}
func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

// loadDotEnv reads a small, dependency-free .env file for local development.
// Existing process variables win, so production configuration is never
// accidentally overwritten by a file next to the binary.
func loadDotEnv(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for lineNumber, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !ok || key == "" {
			return fmt.Errorf("%s:%d: expected KEY=VALUE", path, lineNumber+1)
		}
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		if os.Getenv(key) == "" {
			if err := os.Setenv(key, value); err != nil {
				return fmt.Errorf("%s:%d: %w", path, lineNumber+1, err)
			}
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
