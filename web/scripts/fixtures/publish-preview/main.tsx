import React from "react";
import { createRoot } from "react-dom/client";
import "./fixture.css";
import { PublishPreviewSheet } from "../../../src/pages/reviewdesk/PublishPreviewSheet";
import { fixtureFor } from "./fixtures";

const params = new URLSearchParams(window.location.search);
const fixtureName = params.get("fixture") ?? "clean";
const theme = params.get("theme") === "dark" ? "dark" : "light";
document.documentElement.classList.toggle("dark", theme === "dark");
document.documentElement.style.colorScheme = theme;
document.body.style.background = "var(--canvas)";

const root = createRoot(document.getElementById("fixture-root")!);
const props = fixtureFor(fixtureName);
root.render(
  <React.StrictMode>
    <div className="min-h-screen bg-canvas p-4 text-ink" data-fixture={fixtureName} data-theme={theme}>
      <PublishPreviewSheet
        {...props}
        onCopyText={(_key: string, text: string) => {
          (window as unknown as { __lastCopied?: string }).__lastCopied = text;
        }}
      />
    </div>
  </React.StrictMode>,
);
