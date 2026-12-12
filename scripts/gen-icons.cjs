// 由 build/appicon.svg 生成 build/appicon.png (1024) 与 build/windows/icon.ico (16~256)。
// 依赖 @resvg/resvg-js（不加入项目依赖，临时安装后用 NODE_PATH 指向即可）：
//   NODE_PATH=<tmp>/node_modules node scripts/gen-icons.cjs
const fs = require('fs');
const os = require('os');
const path = require('path');
const { Resvg } = require('@resvg/resvg-js');

const root = path.resolve(__dirname, '..');
const svg = fs.readFileSync(path.join(root, 'build', 'appicon.svg'));
const render = (size) => new Resvg(svg, { fitTo: { mode: 'width', value: size } }).render().asPng();

fs.writeFileSync(path.join(root, 'build', 'appicon.png'), render(1024));

const sizes = [16, 24, 32, 48, 64, 128, 256];
const pngs = sizes.map(render);
const header = Buffer.alloc(6);
header.writeUInt16LE(0, 0);
header.writeUInt16LE(1, 2);
header.writeUInt16LE(sizes.length, 4);
const entries = Buffer.alloc(16 * sizes.length);
let offset = 6 + entries.length;
sizes.forEach((s, i) => {
  const e = i * 16;
  entries.writeUInt8(s >= 256 ? 0 : s, e);
  entries.writeUInt8(s >= 256 ? 0 : s, e + 1);
  entries.writeUInt8(0, e + 2);
  entries.writeUInt8(0, e + 3);
  entries.writeUInt16LE(1, e + 4);
  entries.writeUInt16LE(32, e + 6);
  entries.writeUInt32LE(pngs[i].length, e + 8);
  entries.writeUInt32LE(offset, e + 12);
  offset += pngs[i].length;
});
fs.writeFileSync(path.join(root, 'build', 'windows', 'icon.ico'), Buffer.concat([header, entries, ...pngs]));

// 预览图（小尺寸检查清晰度）
const prev = path.join(os.tmpdir(), 'ua-icon-preview');
fs.mkdirSync(prev, { recursive: true });
fs.writeFileSync(path.join(prev, '256.png'), pngs[6]);
fs.writeFileSync(path.join(prev, '32.png'), pngs[2]);
console.log('ok', path.join(root, 'build', 'appicon.png'), path.join(root, 'build', 'windows', 'icon.ico'));
console.log('preview', prev);
