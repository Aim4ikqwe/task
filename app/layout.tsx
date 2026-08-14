import type { Metadata } from "next";
import { Geist, Geist_Mono } from "next/font/google";
import "./globals.css";

const geistSans = Geist({
  variable: "--font-geist-sans",
  subsets: ["latin"],
});

const geistMono = Geist_Mono({
  variable: "--font-geist-mono",
  subsets: ["latin"],
});

export const metadata: Metadata = {
  title: "Mood News Grid — меняется перспектива, не факты",
  description: "Реальные новости в разных эмоциональных режимах с проверкой сохранности фактов.",
  icons: {
    icon: "/favicon.svg",
    shortcut: "/favicon.svg",
  },
  openGraph: {
    title: "Mood News Grid",
    description: "Реальные новости в разных эмоциональных режимах с проверкой сохранности фактов.",
    images: ["/desktop%20screen%201.png"],
  },
  twitter: {
    card: "summary_large_image",
    title: "Mood News Grid",
    description: "Реальные новости в разных эмоциональных режимах с проверкой сохранности фактов.",
    images: ["/desktop%20screen%201.png"],
  },
};

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <html lang="ru">
      <body
        className={`${geistSans.variable} ${geistMono.variable} antialiased`}
      >
        {children}
      </body>
    </html>
  );
}
