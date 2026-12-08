import {
  CodeBlock,
  Markdown as FlowdownMarkdown,
  childrenToText,
  getLanguage,
  type LabelOverrides,
} from "@localix-ai/flowdown";
import { highlight } from "@localix-ai/flowdown/highlight";
import {
  quiz,
  answerText,
  type QuizAnswer,
  type QuizForm,
  type QuizResult,
} from "@localix-ai/flowdown/quiz";
import {
  QuizProvider,
  quizComponents,
  type QuizLabels,
} from "@localix-ai/flowdown/quiz/react";
import { widgets, type Value } from "@localix-ai/flowdown/widgets";
import {
  WidgetsProvider,
  widgetsComponents,
  type WidgetEvent,
  type WidgetPolicy,
} from "@localix-ai/flowdown/widgets/react";
import { EyeIcon } from "lucide-react";
import * as React from "react";
import { toast } from "sonner";

import { Button } from "#/components/ui/button";
import { useI18n } from "#/i18n";
import { useArtifactStore } from "#/stores/artifact";

import { ChatImage } from "./image-viewer";
import { InlineHtmlPreview } from "./inline-html-preview";
import { useWidgetsSend } from "./widgets-send-context";

/**
 * Math is a stage of its own, fetched the first time a reply holds a formula.
 * The loader is module-level so its reference is stable across renders.
 */
const loadMath = () => import("@localix-ai/flowdown/math");

/**
 * Generative Markdown (components, state, logic, reader actions) and quiz/ask/cards
 * fences. Created once: a new extension re-reads every block on every render.
 */
const widgetsExtension = widgets();
const quizExtension = quiz();
const extensions = [widgetsExtension, quizExtension];

/**
 * Reader actions reach the model: every event the policy sees is allowed. The only
 * host action a reply may call is `copy` (`app.copy(text)`); any other is dropped.
 */
const allowPolicy: WidgetPolicy = { actions: ["copy"], decide: () => "allow" };

/**
 * Fenced code with the app's own HTML-preview action.
 *
 * flowdown draws the block (language, download, copy, highlighting); an
 * `html` fence additionally renders an isolated inline preview right below
 * the block (published as a network document so the app's strict CSP does
 * not block its scripts) plus a button that opens the same artifact in the
 * full artifacts panel. The button sits under the block so it never
 * collides with the built-in actions.
 */
function MarkdownPre(props: React.ComponentProps<"pre"> & { node?: unknown }) {
  const { children } = props;
  const { t } = useI18n();
  const { openFromCodeBlock } = useArtifactStore();

  const child = React.Children.toArray(children)[0];
  const code = React.isValidElement<{
    className?: string;
    children?: React.ReactNode;
  }>(child)
    ? child
    : null;
  const language = getLanguage(code?.props.className);
  const source = code ? childrenToText(code.props.children) : "";

  return (
    <div className="my-3">
      <CodeBlock {...props} />
      {language === "html" && source.trim() ? (
        <div className="mt-1 space-y-1">
          <InlineHtmlPreview html={source} />
          <div className="flex justify-end">
            <Button
              variant="ghost"
              size="sm"
              aria-label={t("message.preview")}
              title={t("message.preview")}
              onClick={() => openFromCodeBlock(source)}
            >
              <EyeIcon />
              {t("message.preview")}
            </Button>
          </div>
        </div>
      ) : null}
    </div>
  );
}

function MarkdownLink({
  node: _node,
  children,
  href,
  ...props
}: React.ComponentProps<"a"> & { node?: unknown }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noreferrer noopener"
      className="font-medium underline underline-offset-4"
      {...props}
    >
      {children}
    </a>
  );
}

/** Kept module-level: a new map on every render re-renders every block. */
const components = {
  ...widgetsComponents,
  ...quizComponents,
  pre: MarkdownPre,
  a: MarkdownLink,
  img: ChatImage,
};

export interface MarkdownProps {
  children: string;
  /** The text is still arriving: complete its unfinished end and show a caret. */
  streaming?: boolean;
  /** The reply's id: every Generative Markdown reader event carries it. */
  reply?: string;
}

export function Markdown({
  children,
  streaming = false,
  reply,
}: MarkdownProps) {
  const { t } = useI18n();
  const send = useWidgetsSend();

  // A reader's `send("…", { … })`: forward the text **and** the chosen values, so the
  // message the model gets is the reader's actual answer, not the model's fixed label.
  const handleEvent = React.useCallback(
    (event: WidgetEvent) => {
      if (event.type !== "send" || !send) return;
      const hasData = event.data && Object.keys(event.data).length > 0;
      const message = hasData
        ? `${event.text}\n\n${JSON.stringify(event.data)}`
        : event.text;
      send(message);
    },
    [send],
  );

  // The only host action a reply may call (`app.copy(text)`): copy to the clipboard.
  const handleAction = React.useCallback(
    (name: string, args: Value[]) => {
      if (name !== "copy") return;
      const text = args.map((arg) => String(arg)).join(" ");
      void navigator.clipboard?.writeText(text).then(
        () => toast.success(t("markdown.copied")),
        () => toast.error(t("markdown.copySource")),
      );
    },
    [t],
  );

  // A quiz/ask/cards form answered to its end: keep its answers (so it shows as done) and
  // send them to the model as the reader's next message. Locked afterwards to avoid re-sends.
  const [quizAnswers, setQuizAnswers] = React.useState<
    Record<string, readonly QuizAnswer[]>
  >({});
  const [quizDone, setQuizDone] = React.useState(false);
  const handleQuizComplete = React.useCallback(
    (result: QuizResult, form: QuizForm) => {
      setQuizAnswers((prev) => ({ ...prev, [result.form]: result.answers }));
      setQuizDone(true);
      send?.(answerText(form, result.answers));
    },
    [send],
  );

  const quizLabels = React.useMemo<QuizLabels>(
    () => ({
      check: t("markdown.quiz.check"),
      next: t("markdown.quiz.next"),
      back: t("markdown.quiz.back"),
      send: t("markdown.quiz.send"),
      right: t("markdown.quiz.right"),
      wrong: t("markdown.quiz.wrong"),
      several: t("markdown.quiz.several"),
      placeholder: t("markdown.quiz.placeholder"),
      show: t("markdown.quiz.show"),
      knew: t("markdown.quiz.knew"),
      forgot: t("markdown.quiz.forgot"),
      progress: (step, steps) => t("markdown.quiz.progress", { step, steps }),
    }),
    [t],
  );

  const labels = React.useMemo<LabelOverrides>(
    () => ({
      callouts: {
        note: t("markdown.callouts.note"),
        tip: t("markdown.callouts.tip"),
        important: t("markdown.callouts.important"),
        warning: t("markdown.callouts.warning"),
        caution: t("markdown.callouts.caution"),
      },
      variants: t("markdown.variants"),
      fileTree: t("markdown.fileTree"),
      scrollableTable: t("markdown.scrollableTable"),
      scrollableCode: t("markdown.scrollableCode"),
      taskDone: t("markdown.taskDone"),
      taskOpen: t("markdown.taskOpen"),
      diagram: t("markdown.diagram"),
      drawingDiagram: t("markdown.drawingDiagram"),
      diagramFailed: (reason) => t("markdown.diagramFailed", { reason }),
      enlarge: t("markdown.enlarge"),
      showSource: t("markdown.showSource"),
      showDiagram: t("markdown.showDiagram"),
      copySource: t("markdown.copySource"),
      downloadSvg: t("markdown.downloadSvg"),
      zoomIn: t("markdown.zoomIn"),
      zoomOut: t("markdown.zoomOut"),
      fit: t("markdown.fit"),
      actualSize: t("markdown.actualSize"),
      close: t("markdown.close"),
      copy: t("markdown.copy"),
      copied: t("markdown.copied"),
      download: t("markdown.download"),
    }),
    [t],
  );

  return (
    <QuizProvider
      onComplete={handleQuizComplete}
      answers={quizAnswers}
      readOnly={quizDone}
      labels={quizLabels}
    >
      <WidgetsProvider
        reply={reply}
        policy={allowPolicy}
        onEvent={handleEvent}
        onAction={handleAction}
      >
        <FlowdownMarkdown
          streaming={streaming}
          highlight={highlight}
          math={loadMath}
          mermaid
          extensions={extensions}
          components={components}
          labels={labels}
        >
          {children}
        </FlowdownMarkdown>
      </WidgetsProvider>
    </QuizProvider>
  );
}
