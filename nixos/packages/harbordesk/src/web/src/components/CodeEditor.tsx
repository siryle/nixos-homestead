import { useEffect, useLayoutEffect, useRef } from 'react';
import { Compartment, EditorState } from '@codemirror/state';
import {
  EditorView,
  keymap,
  lineNumbers,
  highlightActiveLine,
  highlightActiveLineGutter,
} from '@codemirror/view';
import { defaultKeymap, history, historyKeymap } from '@codemirror/commands';
import { search, searchKeymap } from '@codemirror/search';
import { oneDark } from '@codemirror/theme-one-dark';
import { StreamLanguage } from '@codemirror/language';
import { yaml } from '@codemirror/lang-yaml';
import { json } from '@codemirror/lang-json';
import {
  initialShellState,
  isShellFileName,
  nextShellToken,
  type ShellState,
  type ShellTokenKind,
} from '../shellHighlight';
import { selectCodeLanguage } from '../lib/codeHighlight';

const SHELL_CM_TOKENS: Record<ShellTokenKind, string> = {
  comment: 'comment',
  shebang: 'operator',
  keyword: 'keyword',
  command: 'labelName',
  def: 'propertyName',
  string: 'string',
  variable: 'variable-2',
  flag: 'propertyName',
  number: 'number',
  operator: 'operator',
  atom: 'atom',
};

const shellLanguage = StreamLanguage.define<ShellState>({
  name: 'shell',
  startState: initialShellState,
  copyState: (s) => ({ ...s }),
  token: (stream, state) => {
    const { end, kind } = nextShellToken(stream.string, stream.pos, state);
    stream.pos = end > stream.pos ? end : stream.pos + 1;
    return kind ? SHELL_CM_TOKENS[kind] : null;
  },
  languageData: {
    commentTokens: { line: '#' },
  },
});

export function CodeEditor({
  value,
  onChange,
  name,
  readOnly = false,
  wrap = false,
  fontSize = 14,
  onPosition,
}: {
  value: string;
  onChange: (value: string) => void;
  name: string;
  readOnly?: boolean;
  wrap?: boolean;
  fontSize?: number;
  onPosition?: (position: { line: number; column: number }) => void;
}) {
  const host = useRef<HTMLDivElement>(null),
    view = useRef<EditorView | null>(null);
  const access = useRef(new Compartment()),
    wrapping = useRef(new Compartment());
  const change = useRef(onChange),
    position = useRef(onPosition),
    valueRef = useRef(value);
  change.current = onChange;
  position.current = onPosition;
  valueRef.current = value;
  useLayoutEffect(() => {
    if (!host.current) return;
    const currentValue = valueRef.current;
    const extension = /\.json$/i.test(name)
      ? json()
      : /\.ya?ml$/i.test(name)
        ? yaml()
        : isShellFileName(name, currentValue)
          ? shellLanguage
          : (selectCodeLanguage(name) ?? []);
    const editor = new EditorView({
      parent: host.current,
      state: EditorState.create({
        doc: currentValue,
        extensions: [
          oneDark,
          lineNumbers(),
          highlightActiveLine(),
          highlightActiveLineGutter(),
          history(),
          search({ top: true }),
          keymap.of([...searchKeymap, ...defaultKeymap, ...historyKeymap]),
          EditorState.tabSize.of(2),
          EditorState.lineSeparator.of(
            currentValue.match(/\r\n|\r|\n/)?.[0] ?? '\n',
          ),
          access.current.of([
            EditorState.readOnly.of(readOnly),
            EditorView.editable.of(!readOnly),
          ]),
          wrapping.current.of(wrap ? EditorView.lineWrapping : []),
          extension,
          EditorView.theme({
            '&': { height: '100%', fontSize: 'inherit', background: '#101827' },
            '.cm-scroller': {
              overflow: 'auto',
              fontFamily: 'ui-monospace,Consolas,monospace',
              lineHeight: '1.8',
            },
            '.cm-gutters': {
              background: '#101827',
              borderRight: '1px solid #263650',
            },
            '.cm-content': { padding: '12px 0' },
          }),
          EditorView.contentAttributes.of({
            'aria-label': name,
            spellcheck: 'false',
          }),
          EditorView.updateListener.of((update) => {
            if (update.docChanged) change.current(update.state.sliceDoc());
            if (update.docChanged || update.selectionSet) {
              const head = update.state.selection.main.head;
              const line = update.state.doc.lineAt(head);
              position.current?.({
                line: line.number,
                column: head - line.from + 1,
              });
            }
          }),
        ],
      }),
    });
    view.current = editor;
    return () => {
      view.current = null;
      editor.destroy();
    };
  }, [name]);
  useEffect(() => {
    const editor = view.current;
    if (
      editor &&
      editor.state.doc.toString() !== value.replace(/\r\n|\r/g, '\n')
    )
      editor.dispatch({
        changes: { from: 0, to: editor.state.doc.length, insert: value },
      });
  }, [value]);
  useEffect(() => {
    view.current?.dispatch({
      effects: access.current.reconfigure([
        EditorState.readOnly.of(readOnly),
        EditorView.editable.of(!readOnly),
      ]),
    });
  }, [readOnly]);
  useEffect(() => {
    view.current?.dispatch({
      effects: wrapping.current.reconfigure(
        wrap ? EditorView.lineWrapping : [],
      ),
    });
  }, [wrap]);
  return (
    <div
      ref={host}
      className="h-full min-h-0 w-full overflow-hidden"
      style={{ fontSize }}
    />
  );
}
