import type {
  AttachmentRepository,
  ChatRepository,
} from "#/domain/chat/ports";
import type { AuthAdapter } from "#/domain/auth/ports";

let chatRepositoryPromise: Promise<ChatRepository> | null = null;
let attachmentRepositoryPromise: Promise<AttachmentRepository> | null = null;
let authAdapterPromise: Promise<AuthAdapter> | null = null;

export function getChatRepository(): Promise<ChatRepository> {
  if (!chatRepositoryPromise) {
    chatRepositoryPromise = import("#/adapters/api/api-chat-repository").then(
      (m) => m.apiChatRepository,
    );
  }
  return chatRepositoryPromise;
}

export function getAttachmentRepository(): Promise<AttachmentRepository> {
  if (!attachmentRepositoryPromise) {
    attachmentRepositoryPromise = import(
      "#/adapters/api/api-attachment-repository"
    ).then((m) => m.apiAttachmentRepository);
  }
  return attachmentRepositoryPromise;
}

export function getAuthAdapter(): Promise<AuthAdapter> {
  if (!authAdapterPromise) {
    authAdapterPromise = import("#/adapters/api/api-auth-adapter").then(
      (m) => m.apiAuthAdapter,
    );
  }
  return authAdapterPromise;
}
