/**
 * Lightweight zero-dependency CodeMirror StreamLanguage highlighters for common
 * text, configuration, markup, query, and source files in HarborDesk QuickLook.
 */
import { StreamLanguage, type StreamParser } from '@codemirror/language';

type State = {
  inBlockComment?: boolean;
  inString?: string | null;
};

function makeKeywordParser(
  keywords: Set<string>,
  atoms: Set<string>,
  types: Set<string>,
  opts: {
    lineComment?: string;
    blockComment?: boolean;
    hashComment?: boolean;
    preprocessor?: boolean;
    strings?: string[];
  } = {},
): StreamParser<State> {
  const strings = opts.strings ?? ['"', "'"];
  return {
    startState: () => ({ inBlockComment: false, inString: null }),
    token(stream, state) {
      if (state.inBlockComment) {
        if (stream.match(/.*?\*\//)) {
          state.inBlockComment = false;
        } else {
          stream.skipToEnd();
        }
        return 'comment';
      }
      if (state.inString) {
        const quote = state.inString;
        while (!stream.eol()) {
          const ch = stream.next();
          if (ch === '\\') {
            stream.next();
          } else if (ch === quote) {
            state.inString = null;
            break;
          }
        }
        return 'string';
      }
      if (stream.eatSpace()) return null;

      if (opts.lineComment && stream.match(opts.lineComment)) {
        stream.skipToEnd();
        return 'comment';
      }
      if (opts.hashComment && stream.peek() === '#') {
        stream.skipToEnd();
        return 'comment';
      }
      if (opts.blockComment && stream.match('/*')) {
        state.inBlockComment = true;
        if (stream.match(/.*?\*\//)) state.inBlockComment = false;
        else stream.skipToEnd();
        return 'comment';
      }
      if (opts.preprocessor && stream.sol() && stream.match(/^\s*#\s*[a-zA-Z_]+/)) {
        return 'meta';
      }
      const ch = stream.peek();
      if (ch && strings.includes(ch)) {
        stream.next();
        state.inString = ch;
        while (!stream.eol()) {
          const c = stream.next();
          if (c === '\\') {
            stream.next();
          } else if (c === ch) {
            state.inString = null;
            break;
          }
        }
        return 'string';
      }
      if (ch === '@' && stream.match(/^@[A-Za-z_][\w.]*/)) {
        return 'meta';
      }
      if (stream.match(/^0[xXbBoO][\da-fA-F_]+/) || stream.match(/^\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/)) {
        return 'number';
      }
      if (stream.match(/^[A-Za-z_$][\w$]*/)) {
        const word = stream.current();
        if (keywords.has(word)) return 'keyword';
        if (atoms.has(word)) return 'atom';
        if (types.has(word)) return 'typeName';
        return 'variableName';
      }
      if (stream.match(/^[+\-*/%=!<>&|^~?:.,;()[\]{}]+/)) {
        return 'operator';
      }
      stream.next();
      return null;
    },
  };
}

const iniLanguage = StreamLanguage.define<{ inString: string | null }>({
  name: 'ini',
  startState: () => ({ inString: null }),
  token(stream, state) {
    if (state.inString) {
      while (!stream.eol()) {
        const ch = stream.next();
        if (ch === '\\') stream.next();
        else if (ch === state.inString) {
          state.inString = null;
          break;
        }
      }
      return 'string';
    }
    if (stream.eatSpace()) return null;
    if (stream.sol() && (stream.peek() === '#' || stream.peek() === ';')) {
      stream.skipToEnd();
      return 'comment';
    }
    if (stream.peek() === '#' && stream.match(/\s*#/)) {
      stream.skipToEnd();
      return 'comment';
    }
    if (stream.sol() && stream.match(/^\[[^\]]+\]/)) {
      return 'heading';
    }
    if (stream.sol() && stream.match(/^(?:export\s+)?[A-Za-z_][\w.\-]*(?=\s*[=:])/)) {
      return 'propertyName';
    }
    if (stream.match(/^[=:]/)) return 'operator';
    const ch = stream.peek();
    if (ch === '"' || ch === "'") {
      stream.next();
      state.inString = ch;
      while (!stream.eol()) {
        const c = stream.next();
        if (c === '\\') stream.next();
        else if (c === ch) {
          state.inString = null;
          break;
        }
      }
      return 'string';
    }
    if (stream.match(/^\$\{[^}]+\}/) || stream.match(/^\$[A-Za-z_]\w*/)) {
      return 'variable-2';
    }
    if (stream.match(/^(?:true|false|yes|no|on|off|null)\b/i)) {
      return 'atom';
    }
    if (stream.match(/^-?\d+(?:\.\d+)?(?:\s*(?:ms|s|m|h|d|kb|mb|gb|tb|b))?\b/i)) {
      return 'number';
    }
    stream.next();
    return null;
  },
});

const xmlLanguage = StreamLanguage.define<{ inComment: boolean; inTag: boolean }>({
  name: 'xml-html',
  startState: () => ({ inComment: false, inTag: false }),
  token(stream, state) {
    if (state.inComment) {
      if (stream.match(/.*?-->/)) state.inComment = false;
      else stream.skipToEnd();
      return 'comment';
    }
    if (stream.match('<!--')) {
      state.inComment = true;
      if (stream.match(/.*?-->/)) state.inComment = false;
      else stream.skipToEnd();
      return 'comment';
    }
    if (stream.match(/^<![A-Za-z][^>]*>/)) return 'meta';
    if (state.inTag) {
      if (stream.eatSpace()) return null;
      if (stream.match(/^\/>|^>/)) {
        state.inTag = false;
        return 'angleBracket';
      }
      if (stream.match(/^"[^"]*"/) || stream.match(/^'[^']*'/)) return 'string';
      if (stream.match(/^[A-Za-z_:][\w.:-]*/)) return 'attributeName';
      if (stream.eat('=')) return 'operator';
      stream.next();
      return null;
    }
    if (stream.match(/^<\/?[A-Za-z_][\w.:-]*/)) {
      state.inTag = true;
      return 'tagName';
    }
    if (stream.match(/^&[A-Za-z0-9#]+;/)) return 'atom';
    stream.next();
    return null;
  },
});

const markdownLanguage = StreamLanguage.define<{ inFence: boolean }>({
  name: 'markdown-lite',
  startState: () => ({ inFence: false }),
  token(stream, state) {
    if (stream.sol() && stream.match(/^```/)) {
      state.inFence = !state.inFence;
      stream.skipToEnd();
      return 'meta';
    }
    if (state.inFence) {
      stream.skipToEnd();
      return 'string';
    }
    if (stream.sol() && stream.match(/^#{1,6}\s+.*$/)) return 'heading';
    if (stream.sol() && stream.match(/^>\s*/)) return 'quote';
    if (stream.sol() && stream.match(/^(?:[-*+]|\d+\.)\s+/)) return 'keyword';
    if (stream.match(/^`[^`]+`/)) return 'string';
    if (stream.match(/^\*\*[^*]+\*\*/)) return 'strong';
    if (stream.match(/^\*[^*]+\*/)) return 'emphasis';
    if (stream.match(/^\[[^\]]+\]\([^)]+\)/)) return 'link';
    if (stream.match(/^https?:\/\/\S+/)) return 'link';
    stream.next();
    return null;
  },
});

const cssLanguage = StreamLanguage.define<State>({
  name: 'css-lite',
  startState: () => ({ inBlockComment: false, inString: null }),
  token(stream, state) {
    if (state.inBlockComment) {
      if (stream.match(/.*?\*\//)) state.inBlockComment = false;
      else stream.skipToEnd();
      return 'comment';
    }
    if (stream.eatSpace()) return null;
    if (stream.match('/*')) {
      state.inBlockComment = true;
      if (stream.match(/.*?\*\//)) state.inBlockComment = false;
      else stream.skipToEnd();
      return 'comment';
    }
    if (stream.match(/^\/\/.*$/)) return 'comment';
    if (stream.match(/^@[A-Za-z-]+/)) return 'meta';
    if (stream.match(/^"[^"]*"/) || stream.match(/^'[^']*'/)) return 'string';
    if (stream.match(/^#[0-9a-fA-F]{3,8}\b/)) return 'atom';
    if (stream.match(/^-?\d+(?:\.\d+)?(?:px|rem|em|vh|vw|%|s|ms|deg)?\b/)) return 'number';
    if (stream.match(/^--[A-Za-z0-9-]+/)) return 'variable-2';
    if (stream.match(/^[a-z-]+(?=\s*:)/)) return 'propertyName';
    if (stream.match(/^[.#]?[A-Za-z_][\w-]*/)) return 'tagName';
    stream.next();
    return null;
  },
});

const logLanguage = StreamLanguage.define({
  name: 'log',
  token(stream) {
    if (stream.eatSpace()) return null;
    if (stream.match(/^\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?/)) {
      return 'meta';
    }
    if (stream.match(/^(?:ERROR|FATAL|CRITICAL|PANIC|FAIL|ERR)\b/i)) return 'invalid';
    if (stream.match(/^(?:WARN|WARNING)\b/i)) return 'atom';
    if (stream.match(/^(?:INFO|NOTICE|OK|SUCCESS)\b/i)) return 'typeName';
    if (stream.match(/^(?:DEBUG|TRACE)\b/i)) return 'comment';
    if (stream.match(/^\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?/)) return 'number';
    if (stream.match(/^https?:\/\/\S+/)) return 'link';
    if (stream.match(/^"[^"]*"/) || stream.match(/^'[^']*'/)) return 'string';
    if (stream.match(/^(?:GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS)\b/)) return 'keyword';
    if (stream.match(/^\b[2-5]\d\d\b/)) return 'number';
    stream.next();
    return null;
  },
});

const jsTsLanguage = StreamLanguage.define(
  makeKeywordParser(
    new Set([
      'import', 'export', 'from', 'default', 'as', 'function', 'return', 'const', 'let', 'var',
      'if', 'else', 'for', 'while', 'do', 'switch', 'case', 'break', 'continue', 'try', 'catch',
      'finally', 'throw', 'new', 'class', 'extends', 'implements', 'interface', 'type', 'enum',
      'async', 'await', 'of', 'in', 'typeof', 'instanceof', 'void', 'delete', 'yield', 'public',
      'private', 'protected', 'readonly', 'static', 'this', 'super',
    ]),
    new Set(['true', 'false', 'null', 'undefined', 'NaN', 'Infinity']),
    new Set(['string', 'number', 'boolean', 'any', 'unknown', 'never', 'object', 'Promise', 'Array', 'Map', 'Set', 'Record']),
    { lineComment: '//', blockComment: true, strings: ['"', "'", '`'] },
  ),
);

const pythonLanguage = StreamLanguage.define(
  makeKeywordParser(
    new Set([
      'def', 'class', 'return', 'import', 'from', 'as', 'if', 'elif', 'else', 'for', 'while',
      'break', 'continue', 'pass', 'try', 'except', 'finally', 'raise', 'with', 'lambda', 'yield',
      'async', 'await', 'and', 'or', 'not', 'in', 'is', 'global', 'nonlocal', 'assert', 'del',
    ]),
    new Set(['True', 'False', 'None', 'self', 'cls']),
    new Set(['int', 'float', 'str', 'bool', 'list', 'dict', 'set', 'tuple', 'bytes', 'object']),
    { hashComment: true, strings: ['"', "'"] },
  ),
);

const cFamilyLanguage = StreamLanguage.define(
  makeKeywordParser(
    new Set([
      'package', 'import', 'func', 'var', 'const', 'type', 'struct', 'interface', 'map', 'chan',
      'go', 'defer', 'select', 'range', 'return', 'if', 'else', 'for', 'switch', 'case', 'default',
      'break', 'continue', 'fallthrough', 'fn', 'let', 'mut', 'pub', 'use', 'mod', 'impl', 'trait',
      'match', 'enum', 'async', 'await', 'class', 'public', 'private', 'protected', 'static', 'final',
      'void', 'new', 'try', 'catch', 'finally', 'throw', 'throws', 'extends', 'implements', 'return',
      'sizeof', 'typedef', 'namespace', 'template', 'virtual', 'override', 'auto', 'extern',
    ]),
    new Set(['true', 'false', 'nil', 'null', 'None', 'Some', 'Ok', 'Err', 'iota', 'self', 'this']),
    new Set([
      'int', 'int8', 'int16', 'int32', 'int64', 'uint', 'uint8', 'uint16', 'uint32', 'uint64',
      'float32', 'float64', 'double', 'char', 'bool', 'string', 'byte', 'rune', 'error', 'any',
      'i32', 'i64', 'u32', 'u64', 'usize', 'f32', 'f64', 'String', 'Vec', 'Option', 'Result',
    ]),
    { lineComment: '//', blockComment: true, preprocessor: true, strings: ['"', "'", '`'] },
  ),
);

const sqlLanguage = StreamLanguage.define({
  name: 'sql-lite',
  startState: () => ({ inBlockComment: false }),
  token(stream, state: { inBlockComment: boolean }) {
    if (state.inBlockComment) {
      if (stream.match(/.*?\*\//)) state.inBlockComment = false;
      else stream.skipToEnd();
      return 'comment';
    }
    if (stream.eatSpace()) return null;
    if (stream.match('--')) {
      stream.skipToEnd();
      return 'comment';
    }
    if (stream.match('/*')) {
      state.inBlockComment = true;
      if (stream.match(/.*?\*\//)) state.inBlockComment = false;
      else stream.skipToEnd();
      return 'comment';
    }
    if (stream.match(/^'(?:''|[^'])*'/)) return 'string';
    if (stream.match(/^"[^"]*"/) || stream.match(/^`[^`]*`/)) return 'variableName';
    if (stream.match(/^\d+(?:\.\d+)?/)) return 'number';
    if (stream.match(/^[A-Za-z_]\w*/)) {
      const upper = stream.current().toUpperCase();
      if (
        new Set([
          'SELECT', 'FROM', 'WHERE', 'JOIN', 'LEFT', 'RIGHT', 'INNER', 'OUTER', 'ON', 'AS',
          'INSERT', 'INTO', 'VALUES', 'UPDATE', 'SET', 'DELETE', 'CREATE', 'ALTER', 'DROP',
          'TABLE', 'INDEX', 'VIEW', 'DATABASE', 'IF', 'NOT', 'EXISTS', 'PRIMARY', 'KEY',
          'ORDER', 'BY', 'GROUP', 'HAVING', 'LIMIT', 'OFFSET', 'UNION', 'ALL', 'DISTINCT',
          'AND', 'OR', 'IN', 'IS', 'LIKE', 'BETWEEN', 'BEGIN', 'COMMIT', 'ROLLBACK', 'DEFAULT',
        ]).has(upper)
      ) {
        return 'keyword';
      }
      if (new Set(['NULL', 'TRUE', 'FALSE']).has(upper)) return 'atom';
      if (new Set(['INT', 'INTEGER', 'BIGINT', 'TEXT', 'VARCHAR', 'BOOLEAN', 'BLOB', 'REAL', 'DATETIME', 'TIMESTAMP']).has(upper)) {
        return 'typeName';
      }
      return 'variableName';
    }
    stream.next();
    return null;
  },
});

const dockerfileLanguage = StreamLanguage.define(
  makeKeywordParser(
    new Set([
      'FROM', 'AS', 'RUN', 'CMD', 'LABEL', 'EXPOSE', 'ENV', 'ADD', 'COPY', 'ENTRYPOINT',
      'VOLUME', 'USER', 'WORKDIR', 'ARG', 'ONBUILD', 'STOPSIGNAL', 'HEALTHCHECK', 'SHELL',
      'server', 'location', 'upstream', 'http', 'events', 'proxy_pass', 'listen', 'server_name',
      'root', 'index', 'return', 'rewrite', 'ssl_certificate', 'ssl_certificate_key',
    ]),
    new Set(['on', 'off', 'true', 'false']),
    new Set([]),
    { hashComment: true, strings: ['"', "'"] },
  ),
);

/**
 * Selects a CodeMirror syntax-highlighting language extension for common files.
 */
export function selectCodeLanguage(name: string): StreamLanguage<unknown> | null {
  const lower = name.toLowerCase();
  const base = lower.split('/').pop() ?? lower;

  if (base === 'dockerfile' || base.startsWith('dockerfile.') || /\.(nginx|caddyfile)$/.test(base) || base === 'caddyfile' || base === 'nginx.conf') {
    return dockerfileLanguage as unknown as StreamLanguage<unknown>;
  }
  if (
    base === '.env' ||
    base.endsWith('.env') ||
    base.includes('.env.') ||
    /\.(ini|cfg|conf|toml|properties|editorconfig|gitconfig|service|timer|socket|mount)$/.test(base)
  ) {
    return iniLanguage as unknown as StreamLanguage<unknown>;
  }
  if (/\.(xml|html?|svg|vue|plist|csproj|xsl)$/.test(base)) {
    return xmlLanguage as unknown as StreamLanguage<unknown>;
  }
  if (/\.(md|markdown|mdx)$/.test(base)) {
    return markdownLanguage as unknown as StreamLanguage<unknown>;
  }
  if (/\.(css|scss|less)$/.test(base)) {
    return cssLanguage as unknown as StreamLanguage<unknown>;
  }
  if (/\.sql$/.test(base)) {
    return sqlLanguage as unknown as StreamLanguage<unknown>;
  }
  if (/\.log$/.test(base)) {
    return logLanguage as unknown as StreamLanguage<unknown>;
  }
  if (/\.(js|jsx|mjs|cjs|ts|tsx)$/.test(base)) {
    return jsTsLanguage as unknown as StreamLanguage<unknown>;
  }
  if (/\.pyw?$/.test(base)) {
    return pythonLanguage as unknown as StreamLanguage<unknown>;
  }
  if (/\.(go|rs|c|h|cc|cpp|hpp|java|kt|kts|cs|swift|php|nix)$/.test(base)) {
    return cFamilyLanguage as unknown as StreamLanguage<unknown>;
  }
  return null;
}

export { detectCodeLanguageLabel } from './fileMeta';
