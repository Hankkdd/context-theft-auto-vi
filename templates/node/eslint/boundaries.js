// 依賴方向：docs/architecture.md「模組」那張表。
import path from 'node:path';

// 這兩個資料夾底下，每個子項目各自獨立。
const GROUPS = new Set(['features', 'external']);

// 回傳檔案所屬的區塊；不在 src 裡回傳 null。
// 沒列名的新資料夾或檔案自成一區，所以預設就受限制。
function zoneOf(srcDir, file) {
  const relative = path.relative(srcDir, file);
  if (relative === '..' || relative.startsWith(`..${path.sep}`)) return null;
  const [top, child] = relative.split(path.sep);
  return GROUPS.has(top) && child ? `${top}/${child}` : top;
}

// 用套件名稱引用自己。prettier-ignore：名稱長短不該影響格式檢查。
// prettier-ignore
const SELF = /^{{name}}(\/|$)/;

// 字串常值或沒有插值的樣板字串；其他情況無法靜態判斷。
function staticString(node) {
  if (node?.type === 'TSLiteralType') return staticString(node.literal);
  if (node?.type === 'Literal' && typeof node.value === 'string') {
    return node.value;
  }
  if (node?.type === 'TemplateLiteral' && node.expressions.length === 0) {
    return node.quasis[0].value.cooked;
  }
  return null;
}

export default {
  meta: {
    type: 'problem',
    schema: [],
    messages: {
      forbidden:
        '{{from}} 不能引用 {{to}}：只能引用 core 和自己（docs/architecture.md「模組」）。',
      outside: 'src 裡的程式不能引用 src 以外的檔案（{{spec}}）。',
      alias: '引用專案內的檔案要用相對路徑，否則檢查不到（{{spec}}）。',
      dynamic: '引用路徑必須是固定字串，否則檢查不到依賴方向。',
    },
  },
  create(context) {
    const srcDir = path.join(context.cwd, 'src');
    const from = zoneOf(srcDir, context.filename);
    // main.ts 負責組裝，可以引用全部。
    if (from === null || from === 'main.ts') return {};

    function check(node) {
      if (!node) return;
      const spec = staticString(node);
      if (spec === null) {
        context.report({ node, messageId: 'dynamic' });
        return;
      }
      if (/^(#|file:|src(\/|$))/.test(spec) || SELF.test(spec)) {
        context.report({ node, messageId: 'alias', data: { spec } });
        return;
      }
      // 其他非相對路徑是套件或 node: 內建模組。
      if (!spec.startsWith('.') && !spec.startsWith('/')) return;

      const target = path.resolve(path.dirname(context.filename), spec);
      const to = zoneOf(srcDir, target);
      if (to === null) {
        context.report({ node, messageId: 'outside', data: { spec } });
      } else if (to !== from && to !== 'core') {
        context.report({
          node,
          messageId: 'forbidden',
          data: { from, to: to || 'src' },
        });
      }
    }

    return {
      ImportDeclaration: (node) => check(node.source),
      ExportAllDeclaration: (node) => check(node.source),
      ExportNamedDeclaration: (node) => check(node.source),
      ImportExpression: (node) => check(node.source),
      TSImportType: (node) => check(node.source ?? node.argument),
      TSExternalModuleReference: (node) => check(node.expression),
      'CallExpression[callee.name="require"]': (node) =>
        check(node.arguments[0]),
      'CallExpression[callee.object.name="vi"][callee.property.name=/^(mock|doMock|importActual|importMock)$/]':
        (node) => {
          const [first] = node.arguments;
          // vi.mock(import('...')) 由 ImportExpression 檢查。
          if (first?.type !== 'ImportExpression') check(first);
        },
    };
  },
};
