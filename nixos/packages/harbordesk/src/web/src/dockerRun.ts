import composerize from 'composerize';
import { parseDocument, stringify } from 'yaml';

// Read shell quoting without expanding variables or running shell commands.
function shellWords(input: string): string[] {
  const words: string[] = [];
  let word = '', quote = '', started = false;
  for (let i = 0; i < input.length; i++) {
    const c = input[i];
    if (c === '\\' && quote !== "'") {
      const next = input[++i];
      if (next === undefined) throw new Error('命令以反斜杠结尾，请补全命令。');
      if (next === '\n') continue;
      if (next === '\r' && input[i + 1] === '\n') { i++; continue; }
      word += quote === '"' && !['$', '`', '"', '\\'].includes(next) ? '\\' + next : next;
      started = true;
    } else if (quote && c === quote) {
      quote = '';
    } else if (!quote && (c === "'" || c === '"')) {
      quote = c; started = true;
    } else if (quote !== "'" && (c === '`' || (c === '$' && input[i + 1] === '('))) {
      throw new Error('请先将命令替换（如 $(pwd) 或反引号）改为实际值，再转换。');
    } else if (!quote && /[|&;<>]/.test(c)) {
      throw new Error('一次只转换一条 docker run 命令，请移除管道、重定向或命令连接符。');
    } else if (!quote && (c === '\n' || c === '\r')) {
      throw new Error('一次只转换一条 docker run 命令，多行命令请使用反斜杠续行。');
    } else if (!quote && /\s/.test(c)) {
      if (started) { words.push(word); word = ''; started = false; }
    } else {
      word += c; started = true;
    }
  }
  if (quote) throw new Error('引号未闭合，请补全单引号或双引号。');
  if (started) words.push(word);
  return words;
}

export function dockerRunToCompose(input: string): { yaml: string; warnings: string[] } {
  if (input.length > 32_768) throw new Error('命令不能超过 32 KB，请缩短后重试。');
  const words = shellWords(input.trim());
  if (words[0] === '$') words.shift();
  if (words[0] === 'sudo') words.shift();
  if (words[0] !== 'docker') throw new Error('请输入以 docker run 开头的完整命令。');
  if (words[1] === 'container') words.splice(1, 1);
  if (words[1] !== 'run') throw new Error('此工具只转换 docker run 或 docker container run 命令。');
  if (words.length < 3) throw new Error('请在 docker run 后填写镜像名称和参数。');

  // Composerize normalizes whitespace before parsing; hide literal characters until mapping is complete.
  let marker = 'STACKPIER_LITERAL_';
  while (input.includes(marker)) marker += '_';
  const literals: string[] = [];
  const protectedWords = words.map(word => {
    if (!word) { literals.push(''); return `${marker}${literals.length - 1}Z`; }
    return word.replace(/[\s'"\\$`]/g, char => {
      literals.push(char);
      return `${marker}${literals.length - 1}Z`;
    });
  });
  const decode = (value: string) => value.replace(new RegExp(`${marker}(\\d+)Z`, 'g'), (_, index) => literals[Number(index)]);
  const command = protectedWords.join(' ');
  let converted: string;
  try { converted = composerize(command, '', 'latest', 2); }
  catch { throw new Error('无法解析命令，请检查镜像名称和参数是否完整。'); }
  const doc = parseDocument(converted);
  if (doc.errors.length) throw new Error('转换结果不是有效 YAML，请检查命令参数。');
  const data = doc.toJS({ maxAliasCount: 100 });
  const services = Object.values(data?.services || {}) as Record<string, unknown>[];
  if (services.length !== 1 || typeof services[0].image !== 'string' || !/^[a-zA-Z0-9][a-zA-Z0-9_.:/@-]*$/.test(decode(services[0].image))) {
    throw new Error('未找到有效镜像，请检查参数是否缺少值，并在最后填写镜像名称。');
  }
  const argumentCount = typeof services[0].command === 'string' ? services[0].command.split(' ').length : 0;
  const options = protectedWords.slice(2, protectedWords.length - argumentCount - 1);
  const valuesFor = (flag: string) => options.flatMap((word, index) => word === flag ? [options[index + 1]] : word.startsWith(flag + '=') ? [word.slice(flag.length + 1)] : []).filter((value): value is string => value !== undefined);
  const stopTimeout = valuesFor('--stop-timeout').at(-1);
  if (stopTimeout !== undefined) {
    const seconds = decode(stopTimeout);
    if (!/^(0|[1-9]\d*)$/.test(seconds) || !Number.isSafeInteger(Number(seconds))) {
      throw new Error('--stop-timeout 需为非负整数秒；无限等待或特殊数值请手动编写 Compose 配置。');
    }
    services[0].stop_grace_period = `${seconds}s`;
  }
  const mounts = valuesFor('--mount');
  let mountIndex = 0;
  if (Array.isArray(services[0].volumes)) {
    services[0].volumes = services[0].volumes.map((volume: unknown) => {
      if (typeof volume === 'string') return volume;
      const mount: Record<string, string | boolean> = {};
      for (const field of (mounts[mountIndex++] || '').split(',')) {
        const separator = field.indexOf('=');
        const key = separator < 0 ? field : field.slice(0, separator);
        const value = separator < 0 ? 'true' : field.slice(separator + 1);
        if (!['type', 'source', 'src', 'target', 'dst', 'destination', 'readonly', 'ro'].includes(key)) {
          throw new Error(`暂不支持 --mount 中的 ${decode(key)} 参数，请改用 -v 或手动编写 Compose 挂载配置。`);
        }
        const name = ({ src: 'source', dst: 'target', destination: 'target', readonly: 'read_only', ro: 'read_only' } as Record<string, string>)[key] || key;
        if (name === 'read_only' && value !== 'true' && value !== 'false') throw new Error('--mount 的 readonly 只能为 true 或 false。');
        mount[name] = name === 'read_only' ? value === 'true' : value;
      }
      mount.type ??= 'volume';
      if (!mount.target) throw new Error('--mount 必须填写 target（或 dst）。');
      if (mount.type === 'volume' && typeof mount.source === 'string') {
        data.volumes ??= {};
        data.volumes[mount.source] = { external: true, name: mount.source };
      }
      return mount;
    });
  }
  if (services[0].tmpfs) services[0].tmpfs = valuesFor('--tmpfs');
  const warnings: string[] = [];
  const comments = converted.split('\n').filter(line => line.startsWith('#'));
  if (comments.some(line => line.startsWith('# ignored'))) {
    const ignored = comments.filter(line => /^# -/.test(line)).map(line => decode(line.slice(2)))
      .filter(option => !(stopTimeout !== undefined && option.startsWith('--stop-timeout=')));
    if (ignored.length) warnings.push('以下参数未转换，请手动核对：' + ignored.join('、'));
  }
  if (data.volumes || data.networks) warnings.push('命名卷和自定义网络按已有资源引用，部署前请确认它们已存在。');
  if (words.some(word => /\$/.test(word))) warnings.push('变量按字面值保留，未读取 Shell 环境；如需 Compose 变量，请在应用栈编辑器中改为 ${变量名} 并配置 .env。');
  if (words.some(word => /^(--rm)(=|$)/.test(word))) warnings.push('--rm 是运行时选项，未写入 Compose；需要临时容器时请使用 docker compose run --rm。');
  // Preserve argument boundaries, including quoted shell scripts and empty arguments.
  if (argumentCount) services[0].command = protectedWords.slice(-argumentCount);
  if (services[0].volume_from) {
    services[0].volumes_from = services[0].volume_from;
    delete services[0].volume_from;
  }
  const serviceName = Object.keys(data.services)[0];
  if (!/^[a-zA-Z0-9._-]+$/.test(serviceName)) {
    data.services = { [serviceName.replace(/[^a-zA-Z0-9._-]/g, '-')]: services[0] };
  }
  delete data.name; // Composerize inserts a placeholder project name; StackPier asks for it when saving.
  const restore = (value: unknown): unknown => {
    if (typeof value === 'string') return decode(value).replace(/\$/g, '$$$$');
    if (Array.isArray(value)) return value.map(restore);
    if (value && typeof value === 'object') return Object.fromEntries(Object.entries(value).map(([key, item]) => [decode(key), restore(item)]));
    return value;
  };
  return { yaml: stringify(restore(data), { indent: 2, lineWidth: 0 }), warnings };
}
