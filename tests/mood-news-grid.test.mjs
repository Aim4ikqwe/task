import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

const root = new URL("../", import.meta.url);

test("snapshot contains 10+ real news items with attributable sources", async () => {
  const raw = await readFile(new URL("public/news.json", root), "utf8");
  const stories = JSON.parse(raw);

  assert.ok(stories.length >= 10, "assignment requires at least 10 real news items");
  for (const story of stories) {
    assert.match(story.title, /\S/);
    assert.match(story.original, /\S/);
    assert.match(story.source, /\S/);
    assert.match(story.url, /^https:\/\//);
    assert.match(story.feedUrl, /^https:\/\//);
    assert.ok(!/example|test news|lorem ipsum/i.test(`${story.title} ${story.original}`));
  }
});

test("interface exposes every required mood and source comparison", async () => {
  const page = await readFile(new URL("app/page.tsx", root), "utf8");

  for (const mood of ["neutral", "joyful", "melancholic", "ironic", "anxious"]) {
    assert.match(page, new RegExp(`id: "${mood}"`));
  }
  assert.match(page, /ИCХОДНЫЙ ТЕКСТ|ИСХОДНЫЙ ТЕКСТ/);
  assert.match(page, /В НОВОМ НАСТРОЕНИИ/);
  assert.match(page, /ОТКРЫТЬ ОРИГИНАЛ/);
  assert.match(page, /ПРОВЕРКА ФАКТОВ/);
  assert.match(page, /AbortController/);
  assert.match(page, /Лента пока пуста/);
  assert.match(page, /ПОКАЗАТЬ ЕЩЁ/);
  assert.match(page, /СГЕНЕРИРОВАТЬ AI-ВЕРСИЮ/);
  assert.match(page, /friendlyAIError/);
  assert.match(page, /NEXT_PUBLIC_API_URL/);
  assert.match(page, /setInterval\(\(\) => void load\(false\), 60_000\)/);
  assert.match(page, /<section className="hero-shell" id="top">/);
  assert.doesNotMatch(page, /className="hero-grid" id="top"/);
});

test("backend contains RSS persistence, cache and a non-silent fact guard", async () => {
  const server = await readFile(new URL("backend/cmd/server/main.go", root), "utf8");

  assert.match(server, /tass\.ru\/rss\/v2\.xml/);
  assert.match(server, /refreshOnInterval/);
  assert.match(server, /MOOD_NEWS_REFRESH_INTERVAL/);
  assert.match(server, /data\/news\.json/);
  assert.match(server, /Rewrites/);
  assert.match(server, /verifyFacts/);
  assert.doesNotMatch(server, /guarded-template/);
  assert.match(server, /OPENROUTER_API_KEY/);
  assert.match(server, /maxNews\s*=\s*100/);
  assert.match(server, /Force\s+bool/);
  assert.match(server, /cached\.Provider == "openrouter"/);
  assert.match(server, /nvidia\/nemotron-3\.5-lightning:free/);
  assert.match(server, /openai\/gpt-oss-20b:free/);
  assert.match(server, /isUsableRussianRewrite/);
  assert.match(server, /news\.Title \+ " " \+ news\.Original/);
});
