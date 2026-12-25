export type TextTokenKind = 'text' | 'hashtag' | 'mention' | 'link';

export interface TextToken {
  kind: TextTokenKind;
  text: string;
  value: string; // normalized target: tag name without '#', username without '@', or clean URL
}

const BOUNDARY_CHARS = new Set([
  '(', '[', '{', '"', "'", '«', '「', '『', '（', '【', ',', ';', '、', '，', '。', '᠂', '᠃',
]);

const TRAILING_URL_PUNCT = /[.,!?;:)\]}»」』）】᠂᠃]+$/;

function isWhitespace(ch: string): boolean {
  return /\s/.test(ch) || ch === '\u202F' || ch === '\u00A0';
}

function isBoundaryBefore(ch: string | undefined): boolean {
  if (!ch) return true;
  return isWhitespace(ch) || BOUNDARY_CHARS.has(ch);
}

function isHashtagChar(ch: string): boolean {
  const cp = ch.codePointAt(0) ?? 0;
  if (cp >= 0x180b && cp <= 0x180f) return true; // Mongolian FVS1-4 & MVS
  return /[\p{L}\p{N}\p{M}_]/u.test(ch);
}

function isMentionChar(ch: string): boolean {
  const cp = ch.codePointAt(0) ?? 0;
  if (cp >= 0x180b && cp <= 0x180f) return true;
  return /[\p{L}\p{N}_-]/u.test(ch);
}

/**
 * Single-pass tokenizer mirroring backend ExtractHashtags / ExtractMentions.
 * Renders clickable #hashtags, @mentions, and http(s) links without v-html.
 */
export function tokenizePostText(raw: string): TextToken[] {
  if (!raw) return [];
  const chars = Array.from(raw);
  const tokens: TextToken[] = [];
  let textStart = 0;

  const flushText = (end: number) => {
    if (end > textStart) {
      const slice = chars.slice(textStart, end).join('');
      tokens.push({ kind: 'text', text: slice, value: slice });
    }
  };

  for (let i = 0; i < chars.length; i++) {
    const ch = chars[i];
    const prev = i > 0 ? chars[i - 1] : undefined;

    // 1. http:// or https:// links (checked first so URL #fragments are not split as hashtags)
    if (
      (ch === 'h' || ch === 'H') &&
      isBoundaryBefore(prev) &&
      (chars.slice(i, i + 8).join('').toLowerCase() === 'https://' ||
        chars.slice(i, i + 7).join('').toLowerCase() === 'http://')
    ) {
      let j = i;
      while (j < chars.length && !isWhitespace(chars[j]) && !'<>"{}|\\^`'.includes(chars[j])) {
        j++;
      }
      const rawUrl = chars.slice(i, j).join('');
      const cleanUrl = rawUrl.replace(TRAILING_URL_PUNCT, '');
      if (cleanUrl.length > 8) {
        const cleanLen = Array.from(cleanUrl).length;
        flushText(i);
        tokens.push({ kind: 'link', text: cleanUrl, value: cleanUrl });
        i = i + cleanLen - 1;
        textStart = i + 1;
        continue;
      }
    }

    // 2. #hashtag
    if (ch === '#' && isBoundaryBefore(prev)) {
      let j = i + 1;
      while (j < chars.length && isHashtagChar(chars[j])) j++;
      if (j > i + 1) {
        const body = chars.slice(i + 1, j).join('').replace(/_+$/, '');
        if (body && /[\p{L}\p{N}]/u.test(body) && Array.from(body).length <= 64) {
          const fullLen = 1 + Array.from(body).length;
          flushText(i);
          tokens.push({ kind: 'hashtag', text: `#${body}`, value: body });
          i = i + fullLen - 1;
          textStart = i + 1;
          continue;
        }
      }
    }

    // 3. @mention
    if (ch === '@' && isBoundaryBefore(prev)) {
      let j = i + 1;
      while (j < chars.length && isMentionChar(chars[j])) j++;
      if (j > i + 1) {
        const rawHandle = chars.slice(i + 1, j).join('');
        const trimmed = rawHandle.replace(/^[_-]+|[_-]+$/g, '');
        const len = Array.from(trimmed).length;
        if (trimmed === rawHandle && len >= 3 && len <= 32) {
          flushText(i);
          tokens.push({ kind: 'mention', text: `@${trimmed}`, value: trimmed });
          i = j - 1;
          textStart = i + 1;
          continue;
        }
      }
    }
  }

  flushText(chars.length);
  return tokens;
}
