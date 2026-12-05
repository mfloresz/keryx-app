import "@localix-ai/flowdown/styles.css";
import "@localix-ai/flowdown/math.css";
import "@localix-ai/flowdown/widgets.css";
import "@localix-ai/flowdown/quiz.css";
import "#/styles.css";

import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import { App } from "#/app/app";

const container = document.getElementById("root");
if (!container) {
  throw new Error("Root container not found");
}

createRoot(container).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
