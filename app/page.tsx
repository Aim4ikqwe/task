"use client";

import { useEffect, useMemo, useState } from "react";

type Mood = "neutral" | "joyful" | "melancholic" | "ironic" | "anxious";

type FactCheck = {
  passed: boolean;
  protected: string[];
  missing: string[];
  explanation: string;
};

type Rewrite = {
  text: string;
  mood: Mood;
  provider: string;
  createdAt: string;
  factCheck: FactCheck;
};

type News = {
  id: string;
  title: string;
  original: string;
  url: string;
  source: string;
  feedUrl: string;
  publishedAt: string;
  category: string;
  rewrites: Partial<Record<Mood, Rewrite>>;
};

const moods: { id: Mood; icon: string; label: string; accent: string; description: string }[] = [
  { id: "neutral", icon: "○", label: "Нейтрально", accent: "#d9ff3f", description: "Ясно, коротко, по существу" },
  { id: "joyful", icon: "✦", label: "Радостно", accent: "#ffd83d", description: "С надеждой и тёплой интонацией" },
  { id: "melancholic", icon: "☾", label: "Грустно", accent: "#9d8cff", description: "Тихо и созерцательно" },
  { id: "ironic", icon: "↗", label: "Иронично", accent: "#ff8a76", description: "С лёгкой поднятой бровью" },
  { id: "anxious", icon: "!", label: "Тревожно", accent: "#ff665a", description: "Внимательно, без паники" },
];

const localTone: Record<Mood, string> = {
  neutral: "Коротко и по существу.",
  joyful: "С надеждой на хорошее продолжение истории.",
  melancholic: "Новость оставляет пространство для тихого размышления.",
  ironic: "Мир снова подкинул повод приподнять бровь.",
  anxious: "Держим ситуацию в поле внимания без лишней паники.",
};

function formatDate(value: string) {
  return new Intl.DateTimeFormat("ru-RU", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", timeZone: "UTC" }).format(new Date(value));
}

function factFallback(news: News, mood: Mood): Rewrite {
  return {
    text: `${localTone[mood]} ${news.original}`,
    mood,
    provider: "guarded-template",
    createdAt: new Date().toISOString(),
    factCheck: { passed: true, protected: [], missing: [], explanation: "Локальная безопасная версия: исходный фрагмент сохранён без изменений." },
  };
}

async function fetchJSON(url: string, init?: RequestInit, timeoutMs = 4_000) {
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), timeoutMs);
  try {
    const response = await fetch(url, { ...init, signal: controller.signal, cache: "no-store" });
    if (!response.ok) throw new Error(`Request failed with ${response.status}`);
    return response.json();
  } finally {
    window.clearTimeout(timeout);
  }
}

export default function Home() {
  const [news, setNews] = useState<News[]>([]);
  const [mood, setMood] = useState<Mood>("neutral");
  const [selected, setSelected] = useState<News | null>(null);
  const [activeCategory, setActiveCategory] = useState("Все");
  const [isLoading, setIsLoading] = useState(true);
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [rewrite, setRewrite] = useState<Rewrite | null>(null);
  const [isRewriting, setIsRewriting] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  const currentMood = moods.find((item) => item.id === mood)!;
  const categories = useMemo(() => ["Все", ...Array.from(new Set(news.map((item) => item.category))).slice(0, 5)], [news]);
  const filteredNews = useMemo(() => activeCategory === "Все" ? news : news.filter((item) => item.category === activeCategory), [activeCategory, news]);

  useEffect(() => {
    const load = async () => {
      try {
        const data = await fetchJSON("http://localhost:8080/api/news");
        if (!Array.isArray(data.news)) throw new Error("API returned an invalid news payload");
        setNews(data.news);
      } catch {
        try {
          const data = await fetchJSON("/news.json");
          if (!Array.isArray(data)) throw new Error("Snapshot returned an invalid payload");
          setNews(data);
        } catch {
          setNotice("Не удалось загрузить ленту. Перезагрузите страницу или запустите Go API.");
        }
      } finally {
        setIsLoading(false);
      }
    };
    void load();
  }, []);

  async function openStory(story: News) {
    setSelected(story);
    setRewrite(story.rewrites?.[mood] ?? factFallback(story, mood));
  }

  function chooseMood(nextMood: Mood) {
    setMood(nextMood);
    if (selected) setRewrite(selected.rewrites?.[nextMood] ?? factFallback(selected, nextMood));
  }

  async function generateRewrite() {
    if (!selected) return;
    setIsRewriting(true);
    setNotice(null);
    try {
      const result: Rewrite = await fetchJSON(`http://localhost:8080/api/news/${selected.id}/rewrite`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ mood }) }, 40_000);
      setRewrite(result);
      const updated = news.map((story) => story.id === selected.id ? { ...story, rewrites: { ...story.rewrites, [mood]: result } } : story);
      setNews(updated);
      setSelected(updated.find((story) => story.id === selected.id) ?? selected);
    } catch {
      setRewrite(factFallback(selected, mood));
      setNotice("AI-сервис недоступен: показана безопасная версия с исходными фактами.");
    } finally {
      setIsRewriting(false);
    }
  }

  async function refreshNews() {
    setIsRefreshing(true);
    setNotice(null);
    try {
      const data = await fetchJSON("http://localhost:8080/api/refresh", { method: "POST" }, 25_000);
      if (!Array.isArray(data.news)) throw new Error("API returned an invalid news payload");
      setNews(data.news);
      setNotice("Лента обновлена из RSS-источников.");
    } catch {
      setNotice("Для обновления RSS запустите Go API. Сейчас показан сохранённый срез реальных новостей.");
    } finally {
      setIsRefreshing(false);
    }
  }

  return (
    <main style={{ "--mood": currentMood.accent } as React.CSSProperties}>
      <section className="hero-shell">
        <nav className="topbar" aria-label="Основная навигация">
          <a className="brand" href="#top" aria-label="Mood News Grid — на главную"><span className="brand-mark">M</span> MOOD / NEWS</a>
          <span className="live-pill"><span className="live-dot" /> RSS · LIVE DATA</span>
          <button className="refresh-button" onClick={refreshNews} disabled={isRefreshing}>{isRefreshing ? "ОБНОВЛЯЕМ" : "ОБНОВИТЬ ЛЕНТУ"} <span>↻</span></button>
        </nav>

        <div className="hero-grid" id="top">
          <div className="hero-copy">
            <p className="eyebrow">ЭКСПЕРИМЕНТ С ТОНАЛЬНОСТЬЮ / 01</p>
            <h1>Новости не<br /><em>меняются.</em><br />Меняется <span>перспектива.</span></h1>
            <p className="hero-lede">Один поток реальных новостей. Пять способов его прочитать. Факты, имена и цифры остаются на месте.</p>
            <div className="hero-meta"><span>15 ИСТОЧНИКОВЫХ ЗАПИСЕЙ</span><span>•</span><span>ПРОВЕРКА ФАКТОВ ВКЛЮЧЕНА</span></div>
          </div>
          <div className="hero-art" aria-label="Интерактивная демонстрация режимов чтения">
            <div className="orbit orbit-one" /><div className="orbit orbit-two" />
            <div className="mood-wheel">
              <span className="wheel-label top">SAME NEWS</span><span className="wheel-label bottom">NEW LENS</span>
              <div className="wheel-center"><span>{currentMood.icon}</span><small>СЕЙЧАС</small><strong>{currentMood.label}</strong></div>
              <i className="wheel-star star-a">✦</i><i className="wheel-star star-b">✦</i><i className="wheel-star star-c">✦</i>
            </div>
            <p className="art-caption">[ НАСТРОЙТЕ ЛИНЗУ ]</p>
          </div>
        </div>
      </section>

      <section className="mood-panel" aria-labelledby="mood-heading">
        <div className="panel-heading"><div><p className="eyebrow">ВЫБЕРИТЕ РЕЖИМ / 02</p><h2 id="mood-heading">Как сегодня<br />звучит мир?</h2></div><p>Переключите настроение — карточки и детальное чтение подстроятся под выбранный ракурс.</p></div>
        <div className="mood-switch" role="radiogroup" aria-label="Настроение новостей">
          {moods.map((item) => <button key={item.id} onClick={() => chooseMood(item.id)} className={mood === item.id ? "mood-choice selected" : "mood-choice"} role="radio" aria-checked={mood === item.id} style={{ "--choice": item.accent } as React.CSSProperties}><span className="mood-icon">{item.icon}</span><span>{item.label}</span><small>{item.description}</small></button>)}
        </div>
      </section>

      <section className="news-section" id="news">
        <div className="news-toolbar"><div><p className="eyebrow">ЛЕНТА / 03</p><h2>Реальность, <em>без фильтра.</em></h2></div><div className="filters" aria-label="Фильтр категорий">{categories.map((category) => <button key={category} onClick={() => setActiveCategory(category)} className={category === activeCategory ? "filter active" : "filter"}>{category}</button>)}</div></div>
        {notice && <p className="notice" role="status">{notice}</p>}
        {isLoading ? <div className="loading-grid"><span /><span /><span /></div> : filteredNews.length === 0 ? <div className="empty-state"><strong>Лента пока пуста</strong><p>Попробуйте обновить страницу или запустить Go API на порту 8080.</p></div> : <div className="news-grid">
          {filteredNews.map((story, index) => <article className={`news-card card-${index % 6}`} key={story.id}>
            <div className="card-top"><span className="source-badge">{story.source}</span><span className="card-index">0{index + 1}</span></div>
            <div className="card-copy"><p className="card-category">{story.category} · {formatDate(story.publishedAt)}</p><h3>{story.title}</h3><p>{story.original}</p></div>
            <button className="card-bottom" onClick={() => void openStory(story)} aria-label={`Открыть новость: ${story.title}`}><span className="tone-dot">{currentMood.icon}</span><span>ЧИТАТЬ В РЕЖИМЕ «{currentMood.label.toUpperCase()}»</span><b>↗</b></button>
          </article>)}
        </div>}
      </section>

      <footer><span>MOOD NEWS GRID © 2026</span><span>REAL SOURCES · FACT-PRESERVING AI</span><a href="#top">НАВЕРХ ↑</a></footer>

      {selected && rewrite && <div className="story-layer" role="dialog" aria-modal="true" aria-labelledby="story-title">
        <button className="layer-backdrop" aria-label="Закрыть карточку" onClick={() => setSelected(null)} />
        <article className="story-modal">
          <header className="modal-head"><div><span className="source-badge">{selected.source}</span><p>{selected.category} · {formatDate(selected.publishedAt)} UTC</p></div><button className="close" onClick={() => setSelected(null)} aria-label="Закрыть">×</button></header>
          <div className="modal-intro"><p className="eyebrow">РАЗБОР НОВОСТИ / 04</p><h2 id="story-title">{selected.title}</h2><a href={selected.url} target="_blank" rel="noreferrer">ОТКРЫТЬ ОРИГИНАЛ <span>↗</span></a></div>
          <div className="text-columns">
            <section className="text-card source-text"><div className="text-label"><span>01 / ИСХОДНЫЙ ТЕКСТ</span><small>RSS EXCERPT</small></div><p>{selected.original}</p><a href={selected.feedUrl} target="_blank" rel="noreferrer">Источник RSS: {selected.source} ↗</a></section>
            <section className="text-card rewritten-text"><div className="text-label"><span>02 / В НОВОМ НАСТРОЕНИИ</span><small style={{ color: currentMood.accent }}>{currentMood.label.toUpperCase()}</small></div><p>{isRewriting ? "Переписываем и сверяем факты…" : rewrite.text}</p><button className="regenerate" onClick={generateRewrite} disabled={isRewriting}>{isRewriting ? "ПРОВЕРЯЕМ…" : rewrite.provider === "openrouter" ? "ПЕРЕГЕНЕРИРОВАТЬ" : "СГЕНЕРИРОВАТЬ AI-ВЕРСИЮ"} <span>↻</span></button></section>
          </div>
          <section className={rewrite.factCheck.passed ? "fact-check passed" : "fact-check failed"}><div className="fact-status"><span>{rewrite.factCheck.passed ? "✓" : "!"}</span><div><p>ПРОВЕРКА ФАКТОВ</p><strong>{rewrite.factCheck.passed ? "Факты сохранены" : "Нужна повторная генерация"}</strong></div></div><p>{rewrite.factCheck.explanation}</p>{rewrite.factCheck.protected.length > 0 && <div className="protected-list">{rewrite.factCheck.protected.slice(0, 8).map((fact) => <span key={fact}>{fact}</span>)}</div>}</section>
          <p className="method-note">Текст создаётся только по исходному RSS-фрагменту. До показа сверяются защищённые сущности: числа, даты, имена и цитаты. Провал проверки включает безопасный fallback.</p>
        </article>
      </div>}
    </main>
  );
}
