export interface PublicModelPreset {
  preset: string;
  label: string;
  description?: string;
  supportsImages: boolean;
  supportsSearch: boolean;
}

export type { AgentKnowledge, ChatAgent } from "#/domain/chat/types";

export interface ChatProject {
  id: string;
  name: string;
  description?: string;
}

export interface PendingAttachment {
  id: string;
  file: File;
  filename: string;
  mediaType: string;
  /** True while the document is being converted to Markdown. */
  converting?: boolean;
  /** Markdown produced by the client-side conversion, if any. */
  convertedMarkdown?: string;
}
