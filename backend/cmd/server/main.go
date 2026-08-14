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
	defaultAddress         = ":8080"
	defaultRefreshInterval = 15 * time.Minute
	maxNews                = 100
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
	{Name: "ТАСС", URL: "https://tass.ru/rss/v2.xml"},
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

	refreshInterval := envDuration("MOOD_NEWS_REFRESH_INTERVAL", defaultRefreshInterval)
	refreshNews(store, "startup")
	go refreshOnInterval(store, refreshInterval)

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
			Mood  string `json:"mood"`
			Force bool   `json:"force"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeError(w, http.StatusBadRequest, errors.New("expected JSON body with mood"))
			return
		}
		rewrite, err := store.rewrite(r.Context(), id, input.Mood, input.Force)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, rewrite)
	})

	address := env("MOOD_NEWS_ADDR", defaultAddress)
	log.Printf("Mood News API is listening on %s; RSS refresh interval: %s", address, refreshInterval)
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
	previousRewrites := make(map[string]map[string]Rewrite, len(s.news))
	for _, existing := range s.news {
		if len(existing.Rewrites) > 0 {
			previousRewrites[existing.ID] = existing.Rewrites
		}
	}
	for index := range imported {
		if rewrites, ok := previousRewrites[imported[index].ID]; ok {
			imported[index].Rewrites = rewrites
		}
	}
	s.news = imported
	err := s.save()
	s.mu.Unlock()
	return err
}

func refreshNews(store *Store, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.refresh(ctx); err != nil {
		log.Printf("RSS refresh (%s) skipped: %v", reason, err)
		return
	}
	log.Printf("RSS refresh (%s) completed: %d news records", reason, len(store.list()))
}

func refreshOnInterval(store *Store, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		refreshNews(store, "scheduled")
	}
}

func (s *Store) rewrite(ctx context.Context, id, mood string, force bool) (Rewrite, error) {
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
		if cached, ok := s.news[index].Rewrites[mood]; ok && cached.Provider == "openrouter" && cached.FactCheck.Passed && isUsableRussianRewrite(cached.Text) && !force {
			s.mu.RUnlock()
			return cached, nil
		}
		news := s.news[index]
		s.mu.RUnlock()
		candidate, provider, err := rewriteWithProvider(ctx, news, mood)
		if err != nil {
			return Rewrite{}, err
		}
		check := verifyFacts(news, candidate)
		if !check.Passed {
			return Rewrite{}, fmt.Errorf("AI version rejected by fact check: %s", check.Explanation)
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
	sourceText := fmt.Sprintf("%s. %s", news.Title, news.Original)
	protectedFacts := extractFacts(news.Title + " " + news.Original)
	prompt := fmt.Sprintf(`Ты редактируешь тон короткой новости на русском языке. Перепиши текст так, чтобы он звучал в настроении «%s», но не меняй и не опускай ни один факт. Обязательно дословно включи защищённые фрагменты: %s. Не делай предположений, не добавляй причин, последствий, оценок или новых действий. Не добавляй комментарий о своей работе. Верни только 1–3 предложения на русском.\nИСХОДНАЯ НОВОСТЬ: %s`, mood, strings.Join(protectedFacts, "; "), sourceText)
	// `openrouter/free` is a router, not a model: it can select a reasoning
	// model that spends the whole response budget on hidden reasoning and sends
	// no visible text.  Start with the model that returns an actual completion
	// for this short editorial task, then keep the router and a second model as
	// fallbacks.  A configured model still always gets the first attempt.
	models := uniqueModels(env("OPENROUTER_MODEL", "nvidia/nemotron-3.5-lightning:free"), "nvidia/nemotron-3.5-lightning:free", "openrouter/free", "openai/gpt-oss-20b:free")
	var lastErr error
	for _, model := range models {
		text, err := completeWithOpenRouter(ctx, key, model, prompt)
		if err == nil {
			return text, "openrouter", nil
		}
		lastErr = err
		log.Printf("AI model %s failed: %v", model, err)
	}
	return "", "", fmt.Errorf("AI generation did not complete after %d attempts: %w", len(models), lastErr)
}

func completeWithOpenRouter(ctx context.Context, key, model, prompt string) (string, error) {
	payload := map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": "You are a fact-preserving Russian news editor."},
			{"role": "user", "content": prompt},
		},
		"temperature": 0.35,
		"max_tokens":  220,
		"reasoning":   map[string]bool{"exclude": true},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://openrouter.ai/api/v1/chat/completions", strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("HTTP-Referer", "http://localhost:3000")
	req.Header.Set("X-Title", "Mood News Grid")
	resp, err := (&http.Client{Timeout: 35 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("provider returned %s: %s", resp.Status, strings.TrimSpace(string(message)))
	}
	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return "", fmt.Errorf("decode provider response: %w", err)
	}
	if len(decoded.Choices) == 0 || strings.TrimSpace(decoded.Choices[0].Message.Content) == "" {
		return "", errors.New("provider returned an empty completion")
	}
	text := strings.TrimSpace(decoded.Choices[0].Message.Content)
	if !isUsableRussianRewrite(text) {
		return "", errors.New("provider returned reasoning or a non-Russian completion")
	}
	return text, nil
}

func isUsableRussianRewrite(text string) bool {
	if len([]rune(text)) < 12 || len([]rune(text)) > 900 {
		return false
	}
	lower := strings.ToLower(text)
	for _, marker := range []string{"thinking process", "analysis:", "step-by-step", "analyze user request", "вот ход рассуждений", "ход рассуждений", "анализ запроса", "судя по всему", "по-видимому", "вероятно", "видимо", "кажется"} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	cyrillic, latin := 0, 0
	for _, char := range text {
		switch {
		case char >= 'А' && char <= 'я', char == 'Ё', char == 'ё':
			cyrillic++
		case char >= 'A' && char <= 'Z', char >= 'a' && char <= 'z':
			latin++
		}
	}
	return cyrillic >= 12 && latin <= cyrillic/2
}

func uniqueModels(models ...string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(models))
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model != "" && !seen[model] {
			seen[model] = true
			result = append(result, model)
		}
	}
	return result
}

func verifyFacts(news News, rewritten string) FactCheck {
	// The UI presents the original title separately. The model rewrites only the
	// RSS excerpt, so checking the excerpt avoids treating an unchanged heading
	// as missing from its body copy.
	protected := extractFacts(news.Title + " " + news.Original)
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

func envDuration(name string, fallback time.Duration) time.Duration {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		log.Printf("invalid %s=%q; using %s", name, value, fallback)
		return fallback
	}
	return duration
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
