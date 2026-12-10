import type { AssistantSpecDetail, AssistantSpecFields } from "../api/types";

export const assistantFields = (f: Partial<AssistantSpecFields> = {}): AssistantSpecFields => ({
  modelId: "claude-haiku-4-5-20251001", principal: "anthropic", provider: "anthropic", providerEnv: "", triage: true, focus: true, links: true,
  triageTimeout: "", focusTimeout: "", linksTimeout: "", note: "Small model for triage, focus and links", ...f,
});

export const assistant = (a: Partial<AssistantSpecDetail> = {}): AssistantSpecDetail => ({
  name: "haiku-assistant", fields: assistantFields(), choices: { principals: ["anthropic", "vertex-sa"], providers: ["anthropic", "vertex", "bedrock"] },
  duties: ["triage", "focus", "links"], providerEnvKeys: [], usedBy: ["fast"], ...a,
});
