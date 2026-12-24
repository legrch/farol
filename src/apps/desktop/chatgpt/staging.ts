// The private copies of an attachment task, as the page is given them. Go makes,
// checks and removes them (apps/engine/modules/chat/infra/repos/staging).

export type ChatGptAttachmentMimeType =
  | "image/png"
  | "image/jpeg"
  | "image/webp"
  | "application/pdf"
  | "text/plain"
  | "text/markdown";

export type StagedChatGptAttachment = Readonly<{
  name: string;
  mimeType: ChatGptAttachmentMimeType;
  bytes: number;
  sha256: string;
  stagedPath: string;
}>;

export type StagedChatGptAttachments = Readonly<{
  operationId: string;
  attachments: readonly StagedChatGptAttachment[];
}>;
