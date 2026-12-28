import type { ResourceLink } from '@modelcontextprotocol/sdk/types.js';
import type { OpenAIModelContextHostState } from '@openai/mcp-extensions/app';

type ComposerState = OpenAIModelContextHostState | undefined;

export function attachedUris(state: ComposerState): Set<string> {
  return new Set(state?.content?.flatMap(item => item.type === 'resource_link' ? [item.uri] : []));
}

// The host replaces its entire context on update. Keep its other blocks in order.
export function attachmentUpdate(state: ComposerState, link: ResourceLink, checked: boolean) {
  let content = state?.content ?? [];
  if (checked) {
    if (!attachedUris(state).has(link.uri)) content = [...content, link];
  } else {
    content = content.filter(item => item.type !== 'resource_link' || item.uri !== link.uri);
  }
  // Count blocks in the outgoing update, including duplicate host references.
  if (content.filter(item => item.type === 'resource_link').length > 10) return undefined;
  return state?.structuredContent ? { content, structuredContent: state.structuredContent } : { content };
}
