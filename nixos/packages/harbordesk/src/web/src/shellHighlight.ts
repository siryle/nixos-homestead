export type ShellTokenKind =
  | 'comment'
  | 'shebang'
  | 'keyword'
  | 'command'
  | 'def'
  | 'string'
  | 'variable'
  | 'flag'
  | 'number'
  | 'operator'
  | 'atom';

export interface ShellState {
  quote: '' | '"' | "'";
  cmdPos: boolean;
  heredoc: string | null;
  heredocStripTabs: boolean;
  heredocExpand: boolean;
}

export interface ShellToken {
  start: number;
  end: number;
  kind: ShellTokenKind;
}

export const SHELL_TOKEN_KINDS: readonly ShellTokenKind[] = [
  'comment',
  'shebang',
  'keyword',
  'command',
  'def',
  'string',
  'variable',
  'flag',
  'number',
  'operator',
  'atom',
];

const SHELL_KEYWORDS = new Set([
  'if',
  'then',
  'elif',
  'else',
  'fi',
  'for',
  'in',
  'do',
  'done',
  'while',
  'until',
  'case',
  'esac',
  'select',
  'function',
  'return',
  'exit',
  'break',
  'continue',
  'local',
  'export',
  'readonly',
  'declare',
  'typeset',
  'unset',
  'shift',
  'trap',
  'eval',
  'exec',
  'source',
  'coproc',
  'time',
]);

const SHELL_ATOMS = new Set(['true', 'false']);

const SHELL_BUILTINS = new Set([
  'echo',
  'printf',
  'read',
  'cd',
  'pwd',
  'set',
  'shopt',
  'test',
  'alias',
  'unalias',
  'ulimit',
  'umask',
  'wait',
  'kill',
  'sleep',
  'let',
  'mapfile',
  'readarray',
  'command',
  'type',
  'which',
  'env',
  'grep',
  'egrep',
  'fgrep',
  'awk',
  'sed',
  'find',
  'xargs',
  'cat',
  'ls',
  'll',
  'la',
  'dir',
  'cp',
  'mv',
  'rm',
  'mkdir',
  'rmdir',
  'touch',
  'ln',
  'chmod',
  'chown',
  'chgrp',
  'stat',
  'tar',
  'gzip',
  'gunzip',
  'bzip2',
  'xz',
  'zip',
  'unzip',
  'curl',
  'wget',
  'docker',
  'podman',
  'systemctl',
  'journalctl',
  'service',
  'crontab',
  'df',
  'du',
  'free',
  'top',
  'htop',
  'ps',
  'ss',
  'netstat',
  'ip',
  'ifconfig',
  'ping',
  'dig',
  'nslookup',
  'nc',
  'uname',
  'whoami',
  'id',
  'hostname',
  'date',
  'mktemp',
  'basename',
  'dirname',
  'realpath',
  'readlink',
  'tee',
  'sort',
  'uniq',
  'head',
  'tail',
  'wc',
  'cut',
  'tr',
  'jq',
  'yq',
  'git',
  'ssh',
  'scp',
  'rsync',
  'nix',
  'nixos-rebuild',
  'apt',
  'apt-get',
  'dpkg',
  'apk',
  'dnf',
  'yum',
  'lsblk',
  'mount',
  'umount',
  'vim',
  'vi',
  'nano',
  'less',
  'more',
  'clear',
  'history',
  'sudo',
  'su',
  'bash',
  'sh',
  'zsh',
  'python',
  'python3',
  'node',
  'npm',
  'go',
  'harbordesk',
]);

export function initialShellState(): ShellState {
  return {
    quote: '',
    cmdPos: true,
    heredoc: null,
    heredocStripTabs: false,
    heredocExpand: true,
  };
}

export function isShellFileName(name: string, content = ''): boolean {
  if (/\.(sh|bash|zsh|ksh|ash|env)$/i.test(name)) return true;
  return /^#!.*\b(?:ba|z|k|a|da)?sh\b/i.test(content);
}

function readVariableEnd(line: string, start: number): number {
  const next = line[start + 1];
  if (!next) return start + 1;
  if (next === '{') {
    let i = start + 2;
    let depth = 1;
    while (i < line.length && depth > 0) {
      if (line[i] === '\\' && i + 1 < line.length) {
        i += 2;
        continue;
      }
      if (line[i] === '{') depth += 1;
      else if (line[i] === '}') depth -= 1;
      i += 1;
    }
    return i;
  }
  if (next === '(') return start + 2;
  if (/[?*@$#!0-9-]/.test(next)) return start + 2;
  if (/[A-Za-z_]/.test(next)) {
    let i = start + 2;
    while (i < line.length && /[A-Za-z0-9_]/.test(line[i])) i += 1;
    return i;
  }
  return start + 1;
}

export function nextShellToken(
  line: string,
  pos: number,
  state: ShellState,
): { end: number; kind: ShellTokenKind | null } {
  const len = line.length;
  if (pos >= len) return { end: len, kind: null };

  // Inside heredoc body
  if (state.heredoc !== null) {
    if (pos === 0) {
      const candidate = state.heredocStripTabs
        ? line.replace(/^\t+/, '')
        : line;
      if (candidate === state.heredoc) {
        state.heredoc = null;
        state.heredocStripTabs = false;
        state.heredocExpand = true;
        state.cmdPos = true;
        return { end: len, kind: 'operator' };
      }
    }
    if (!state.heredocExpand) return { end: len, kind: 'string' };
    const dollar = line.indexOf('$', pos);
    if (dollar === -1) return { end: len, kind: 'string' };
    if (dollar > pos) return { end: dollar, kind: 'string' };
    const end = readVariableEnd(line, pos);
    return {
      end,
      kind: end > pos + 1 ? 'variable' : 'string',
    };
  }

  // Inside single-quoted string
  if (state.quote === "'") {
    const close = line.indexOf("'", pos);
    if (close === -1) return { end: len, kind: 'string' };
    state.quote = '';
    return { end: close + 1, kind: 'string' };
  }

  // Inside double-quoted string (highlight $VAR / ${VAR} inline)
  if (state.quote === '"') {
    const ch = line[pos];
    if (ch === '$') {
      const end = readVariableEnd(line, pos);
      if (end > pos + 1) return { end, kind: 'variable' };
    }
    let i = pos;
    while (i < len) {
      const c = line[i];
      if (c === '\\' && i + 1 < len) {
        i += 2;
        continue;
      }
      if (c === '"') {
        if (i === pos) {
          state.quote = '';
          return { end: i + 1, kind: 'string' };
        }
        return { end: i, kind: 'string' };
      }
      if (c === '$' && i > pos && readVariableEnd(line, i) > i + 1) {
        return { end: i, kind: 'string' };
      }
      i += 1;
    }
    return { end: len, kind: 'string' };
  }

  // Whitespace
  const ch = line[pos];
  if (ch === ' ' || ch === '\t') {
    let i = pos + 1;
    while (i < len && (line[i] === ' ' || line[i] === '\t')) i += 1;
    return { end: i, kind: null };
  }

  // Shebang & comments
  if (ch === '#') {
    if (pos === 0 && line[1] === '!') {
      return { end: len, kind: 'shebang' };
    }
    return { end: len, kind: 'comment' };
  }

  // Quotes
  if (ch === "'") {
    state.cmdPos = false;
    state.quote = "'";
    const close = line.indexOf("'", pos + 1);
    if (close === -1) return { end: len, kind: 'string' };
    state.quote = '';
    return { end: close + 1, kind: 'string' };
  }

  if (ch === '"') {
    state.cmdPos = false;
    state.quote = '"';
    return { end: pos + 1, kind: 'string' };
  }

  // Backtick command substitution
  if (ch === '`') {
    state.cmdPos = false;
    let i = pos + 1;
    while (i < len) {
      if (line[i] === '\\' && i + 1 < len) {
        i += 2;
        continue;
      }
      if (line[i] === '`') return { end: i + 1, kind: 'string' };
      i += 1;
    }
    return { end: len, kind: 'string' };
  }

  // Variables
  if (ch === '$') {
    state.cmdPos = false;
    const end = readVariableEnd(line, pos);
    return { end, kind: end > pos + 1 ? 'variable' : 'operator' };
  }

  // Escape
  if (ch === '\\' && pos + 1 < len) {
    state.cmdPos = false;
    return { end: pos + 2, kind: null };
  }

  // Operators & redirections (check heredoc first)
  const rest = line.slice(pos);
  const heredocMatch = /^(<<-?)\s*(['"]?)([A-Za-z_][A-Za-z0-9_-]*)\2/.exec(
    rest,
  );
  if (heredocMatch) {
    state.heredoc = heredocMatch[3];
    state.heredocStripTabs = heredocMatch[1] === '<<-';
    state.heredocExpand = heredocMatch[2] === '';
    state.cmdPos = false;
    return { end: pos + heredocMatch[1].length, kind: 'operator' };
  }

  const redirMatch = /^(?:\d+>>?|\d+<<?|\d+>&\d+|\d+>&-?|&&|\|\||;;|<<<|>>|<<|==|!=|=~|<=|>=|\[\[|\]\])/.exec(
    rest,
  );
  if (redirMatch) {
    const op = redirMatch[0];
    if (op === '&&' || op === '||' || op === ';;' || op === '[[') {
      state.cmdPos = true;
    }
    return { end: pos + op.length, kind: 'operator' };
  }

  if ('|;&()<>={}!'.includes(ch)) {
    if ('|;&('.includes(ch)) state.cmdPos = true;
    else if (ch === '}') state.cmdPos = true;
    return { end: pos + 1, kind: 'operator' };
  }

  if (ch === '[' || ch === ']') {
    if (ch === '[') state.cmdPos = false;
    return { end: pos + 1, kind: 'operator' };
  }

  // Flags (-euo, --force, -p)
  let inAssignValue = false;
  if (ch === '-' && (pos === 0 || /[\s;|&(]/.test(line[pos - 1]))) {
    const flagMatch = /^--?[A-Za-z0-9][A-Za-z0-9_-]*/.exec(rest);
    if (flagMatch) {
      state.cmdPos = false;
      return { end: pos + flagMatch[0].length, kind: 'flag' };
    }
  }

  // Numbers
  const numMatch = /^(?:0x[0-9a-fA-F]+|\d+(?:\.\d+)?)(?=$|[\s;|&()<>\]\}:"',=])/.exec(
    rest,
  );
  if (numMatch) {
    // Keep cmdPos when this number is the value of a leading env assignment (e.g. FOO=123 docker ps)
    inAssignValue = pos > 0 && line[pos - 1] === '=' && state.cmdPos;
    state.cmdPos = inAssignValue;
    return { end: pos + numMatch[0].length, kind: 'number' };
  }

  // Variable assignment LHS (FOO=bar)
  if (state.cmdPos) {
    const assignMatch = /^([A-Za-z_][A-Za-z0-9_]*)(?=\+?=)/.exec(rest);
    if (assignMatch) {
      return { end: pos + assignMatch[1].length, kind: 'def' };
    }
  }

  // Function definition (foo() {)
  if (state.cmdPos) {
    const fnMatch = /^([A-Za-z_][A-Za-z0-9_-]*)(?=\s*\(\s*\))/.exec(rest);
    if (fnMatch) {
      state.cmdPos = false;
      return { end: pos + fnMatch[1].length, kind: 'def' };
    }
  }

  // Words (commands, keywords, atoms, paths, plain args)
  const wordMatch = /^[^\s;|&()<>"'`$#]+/.exec(rest);
  if (wordMatch) {
    const word = wordMatch[0];
    const end = pos + word.length;
    const isAssignValue = pos > 0 && line[pos - 1] === '=' && state.cmdPos;
    if (isAssignValue) {
      state.cmdPos = true;
      return { end, kind: null };
    }
    if (SHELL_KEYWORDS.has(word)) {
      state.cmdPos =
        word === 'then' ||
        word === 'elif' ||
        word === 'else' ||
        word === 'do' ||
        word === 'if' ||
        word === 'while' ||
        word === 'until' ||
        word === 'time' ||
        word === 'exec' ||
        word === 'eval';
      return { end, kind: 'keyword' };
    }
    if (SHELL_ATOMS.has(word)) {
      state.cmdPos = false;
      return { end, kind: 'atom' };
    }
    if (state.cmdPos) {
      const keepCmdPos =
        word === 'sudo' ||
        word === 'env' ||
        word === 'command' ||
        word === 'nohup';
      state.cmdPos = keepCmdPos;
      return {
        end,
        kind: SHELL_BUILTINS.has(word) || /^[A-Za-z0-9_./-]+$/.test(word)
          ? 'command'
          : null,
      };
    }
    state.cmdPos = false;
    return { end, kind: null };
  }

  state.cmdPos = false;
  return { end: pos + 1, kind: null };
}

export function tokenizeShellLine(line: string): ShellToken[] {
  const state = initialShellState();
  const tokens: ShellToken[] = [];
  let pos = 0;
  while (pos < line.length) {
    const { end, kind } = nextShellToken(line, pos, state);
    const safeEnd = end > pos ? end : pos + 1;
    if (kind) {
      const prev = tokens[tokens.length - 1];
      if (prev && prev.kind === kind && prev.end === pos) {
        prev.end = safeEnd;
      } else {
        tokens.push({ start: pos, end: safeEnd, kind });
      }
    }
    pos = safeEnd;
  }
  return tokens;
}

const PROMPT_PATTERNS: readonly RegExp[] = [
  // [harbordesk@homelab-vm-validation:~]$
  /^\[[^\r\n\]]+@[^\r\n\]]+\]\s*[$#]\s+/,
  // root@debian:/opt/stacks#
  /^[A-Za-z0-9._-]+@[A-Za-z0-9._-]+:[^\r\n]*[$#]\s+/,
  // bash-5.2$ / sh-5.2# / harbordesk-demo$
  /^(?:bash|sh|zsh|ash|harbordesk-demo)(?:-[0-9.]+)?[$#]\s+/,
  // Minimal "$ cmd" prompt
  /^\$\s+/,
];

export function findShellPromptEnd(line: string): number {
  if (!line) return -1;
  for (const re of PROMPT_PATTERNS) {
    const match = re.exec(line);
    if (match) return match[0].length;
  }
  return -1;
}
