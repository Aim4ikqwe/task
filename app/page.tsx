"use client";

import { useEffect, useMemo, useRef, useState } from "react";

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

const apiBaseUrl = (process.env.NEXT_PUBLIC_API_URL || "http://localhost:8080").replace(/\/$/, "");

function formatDate(value: string) {
  return new Intl.DateTimeFormat("ru-RU", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", timeZone: "UTC" }).format(new Date(value));
}

async function fetchJSON(url: string, init?: RequestInit, timeoutMs = 4_000) {
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), timeoutMs);
  try {
    const response = await fetch(url, { ...init, signal: controller.signal, cache: "no-store" });
    const data = await response.json().catch(() => null);
    if (!response.ok) throw new Error(data?.error ?? `Request failed with ${response.status}`);
    return data;
  } finally {
    window.clearTimeout(timeout);
  }
}

function friendlyAIError(error: unknown) {
  const message = error instanceof Error ? error.message : "";
  if (message === "Failed to fetch" || message.includes("NetworkError") || message.includes("aborted")) {
    return `Не удаётся связаться с Go API. Проверьте, что сервер запущен на ${apiBaseUrl}, и попробуйте ещё раз.`;
  }
  if (message.includes("OPENROUTER_API_KEY")) {
    return "В backend/.env не найден OPENROUTER_API_KEY. Добавьте ключ и перезапустите Go API.";
  }
  if (message.includes("fact check")) {
    return "AI-ответ пропустил имя, число или место из исходной новости. Текст не показан — попробуйте сгенерировать ещё раз.";
  }
  if (message.includes("AI generation did not complete") || message.includes("empty completion")) {
    return "Бесплатные AI-модели временно не дали ответ. Приложение попробовало резервные модели — повторите запрос через несколько секунд.";
  }
  return message || "Не удалось создать AI-версию. Попробуйте ещё раз.";
}

export default function Home() {
  const [news, setNews] = useState<News[]>([]);
  const [mood, setMood] = useState<Mood>("neutral");
  const [selected, setSelected] = useState<News | null>(null);
  const [activeCategory, setActiveCategory] = useState("Все");
  const [isLoading, setIsLoading] = useState(true);
  const [rewrite, setRewrite] = useState<Rewrite | null>(null);
  const [isRewriting, setIsRewriting] = useState(false);
  const [rewriteError, setRewriteError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [visibleCount, setVisibleCount] = useState(6);
  const moreNewsRef = useRef<HTMLDivElement>(null);

  const currentMood = moods.find((item) => item.id === mood)!;
  const categories = useMemo(() => ["Все", ...Array.from(new Set(news.map((item) => item.category))).slice(0, 5)], [news]);
  const filteredNews = useMemo(() => activeCategory === "Все" ? news : news.filter((item) => item.category === activeCategory), [activeCategory, news]);
  const visibleNews = filteredNews.slice(0, visibleCount);
  const hasMoreNews = visibleCount < filteredNews.length;

  useEffect(() => {
    let isMounted = true;
    const load = async (withFallback: boolean) => {
      try {
        const data = await fetchJSON(`${apiBaseUrl}/api/news`);
        if (!Array.isArray(data.news)) throw new Error("API returned an invalid news payload");
        if (isMounted) setNews(data.news);
      } catch {
        if (!withFallback) return;
        try {
          const data = await fetchJSON("/news.json");
          if (!Array.isArray(data)) throw new Error("Snapshot returned an invalid payload");
          if (isMounted) setNews(data);
        } catch {
          if (isMounted) setNotice("Не удалось загрузить ленту. Перезагрузите страницу или запустите Go API.");
        }
      } finally {
        if (withFallback && isMounted) setIsLoading(false);
      }
    };
    void load(true);
    const poller = window.setInterval(() => void load(false), 60_000);
    return () => {
      isMounted = false;
      window.clearInterval(poller);
    };
  }, []);

  useEffect(() => {
    const target = moreNewsRef.current;
    if (!target || !hasMoreNews) return;
    const observer = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting) setVisibleCount((current) => Math.min(current + 6, filteredNews.length));
    }, { rootMargin: "360px" });
    observer.observe(target);
    return () => observer.disconnect();
  }, [filteredNews.length, hasMoreNews]);

  async function openStory(story: News) {
    setSelected(story);
    const cached = story.rewrites?.[mood];
    setRewrite(cached?.provider === "openrouter" && cached.factCheck.passed ? cached : null);
    setRewriteError(null);
  }

  function chooseMood(nextMood: Mood) {
    setMood(nextMood);
    if (selected) {
      const cached = selected.rewrites?.[nextMood];
      setRewrite(cached?.provider === "openrouter" && cached.factCheck.passed ? cached : null);
      setRewriteError(null);
    }
  }

  async function generateRewrite(force = false) {
    if (!selected) return;
    setIsRewriting(true);
    setNotice(null);
    setRewriteError(null);
    try {
      const result: Rewrite = await fetchJSON(`${apiBaseUrl}/api/news/${selected.id}/rewrite`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ mood, force }) }, 40_000);
      setRewrite(result);
      const updated = news.map((story) => story.id === selected.id ? { ...story, rewrites: { ...story.rewrites, [mood]: result } } : story);
      setNews(updated);
      setSelected(updated.find((story) => story.id === selected.id) ?? selected);
    } catch (error) {
      setRewrite(null);
      setRewriteError(friendlyAIError(error));
    } finally {
      setIsRewriting(false);
    }
  }

  return (
    <main style={{ "--mood": currentMood.accent } as React.CSSProperties}>
      <section className="hero-shell" id="top">
        <nav className="topbar" aria-label="Основная навигация">
          <a className="brand" href="#top" aria-label="Mood News Grid — на главную"><span className="brand-mark">M</span> MOOD / NEWS</a>
          <span className="live-pill"><span className="live-dot" /> RSS · AUTO UPDATE</span>
        </nav>

        <div className="hero-grid">
          <div className="hero-copy">
            <p className="eyebrow">ЭКСПЕРИМЕНТ С ТОНАЛЬНОСТЬЮ / 01</p>
            <h1>Новости не<br /><em>меняются.</em><br />Меняется <span>перспектива.</span></h1>
            <p className="hero-lede">Один поток реальных новостей. Пять способов его прочитать. Факты, имена и цифры остаются на месте.</p>
            <div className="hero-meta"><span>{news.length || "—"} ИСТОЧНИКОВЫХ ЗАПИСЕЙ</span><span>•</span><span>ПРОВЕРКА ФАКТОВ ВКЛЮЧЕНА</span></div>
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
        <div className="news-toolbar"><div><p className="eyebrow">ЛЕНТА / 03</p><h2>Реальность, <em>без фильтра.</em></h2><p className="feed-count">Показано {Math.min(visibleCount, filteredNews.length)} из {filteredNews.length} новостей</p></div><div className="filters" aria-label="Фильтр категорий">{categories.map((category) => <button key={category} onClick={() => { setActiveCategory(category); setVisibleCount(6); }} className={category === activeCategory ? "filter active" : "filter"}>{category}</button>)}</div></div>
        {notice && <p className="notice" role="status">{notice}</p>}
        {isLoading ? <div className="loading-grid"><span /><span /><span /></div> : filteredNews.length === 0 ? <div className="empty-state"><strong>Лента пока пуста</strong><p>Попробуйте обновить страницу или запустить Go API на порту 8080.</p></div> : <div className="news-grid">
          {visibleNews.map((story, index) => <article className={`news-card card-${index % 6}`} key={story.id}>
            <div className="card-top"><span className="source-badge">{story.source}</span><span className="card-index">0{index + 1}</span></div>
            <div className="card-copy"><p className="card-category">{story.category} · {formatDate(story.publishedAt)}</p><h3>{story.title}</h3><p>{story.original}</p></div>
            <button className="card-bottom" onClick={() => void openStory(story)} aria-label={`Открыть новость: ${story.title}`}><span className="tone-dot">{currentMood.icon}</span><span>ЧИТАТЬ В РЕЖИМЕ «{currentMood.label.toUpperCase()}»</span><b>↗</b></button>
          </article>)}
        </div>}
        {!isLoading && hasMoreNews && <div className="load-more" ref={moreNewsRef}><span>ЗАГРУЖАЕМ СЛЕДУЮЩИЕ НОВОСТИ</span><button onClick={() => setVisibleCount((current) => Math.min(current + 6, filteredNews.length))}>ПОКАЗАТЬ ЕЩЁ <b>↓</b></button></div>}
      </section>

      <footer><span>MOOD NEWS GRID © 2026</span><span>REAL SOURCES · FACT-PRESERVING AI</span><a href="#top">НАВЕРХ ↑</a></footer>

      {selected && <div className="story-layer" role="dialog" aria-modal="true" aria-labelledby="story-title">
        <button className="layer-backdrop" aria-label="Закрыть карточку" onClick={() => setSelected(null)} />
        <article className="story-modal">
          <header className="modal-head"><div><span className="source-badge">{selected.source}</span><p>{selected.category} · {formatDate(selected.publishedAt)} UTC</p></div><button className="close" onClick={() => setSelected(null)} aria-label="Закрыть">×</button></header>
          <div className="modal-intro"><p className="eyebrow">РАЗБОР НОВОСТИ / 04</p><h2 id="story-title">{selected.title}</h2><a href={selected.url} target="_blank" rel="noreferrer">ОТКРЫТЬ ОРИГИНАЛ <span>↗</span></a></div>
          <div className="text-columns">
            <section className="text-card source-text"><div className="text-label"><span>01 / ИСХОДНЫЙ ТЕКСТ</span><small>ФРАГМЕНТ ИЗ НОВОСТИ</small></div><p>{selected.original}</p></section>
            <section className={rewrite ? "text-card rewritten-text" : "text-card rewritten-text rewrite-cta"}><div className="text-label"><span>02 / В НОВОМ НАСТРОЕНИИ</span><small style={{ color: currentMood.accent }}>{currentMood.label.toUpperCase()}</small></div>{rewrite ? <><p>{rewrite.text}</p><button className="regenerate" onClick={() => void generateRewrite(true)} disabled={isRewriting}>ПЕРЕГЕНЕРИРОВАТЬ <span>↻</span></button></> : <div className="rewrite-empty">{isRewriting ? <><span className="rewrite-spinner" /><p>Переписываем и сверяем факты…</p></> : <><p>Нажмите кнопку, чтобы получить новую версию текста в выбранном настроении.</p>{rewriteError && <small className="rewrite-error">{rewriteError}</small>}<button className="regenerate" onClick={() => void generateRewrite()}>СГЕНЕРИРОВАТЬ AI-ВЕРСИЮ <span>↻</span></button></>}</div>}</section>
          </div>
          {rewrite && <section className={rewrite.factCheck.passed ? "fact-check passed" : "fact-check failed"}><div className="fact-status"><span>{rewrite.factCheck.passed ? "✓" : "!"}</span><div><p>ПРОВЕРКА ФАКТОВ</p><strong>{rewrite.factCheck.passed ? "Факты сохранены" : "Нужна повторная генерация"}</strong></div></div><p>{rewrite.factCheck.explanation}</p>{rewrite.factCheck.protected.length > 0 && <div className="protected-list">{rewrite.factCheck.protected.slice(0, 8).map((fact) => <span key={fact}>{fact}</span>)}</div>}</section>}
          <p className="method-note">AI-версия создаётся только по исходному фрагменту. До показа сверяются защищённые сущности: числа, даты, имена и цитаты. Если модель недоступна или проверка не пройдена, текст не показывается.</p>
        </article>
      </div>}
    </main>
  );
}
