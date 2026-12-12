// 由 build/appicon.svg 生成：
//   build/appicon.png (1024)、build/windows/icon.ico (16~256)
//   frontend/public/favicon.svg、favicon.ico (16/32/48)、apple-touch-icon.png (180)
// 依赖 @resvg/resvg-js（不加入项目依赖，临时安装后用 NODE_PATH 指向即可）：
//   NODE_PATH=<tmp>/node_modules node scripts/gen-icons.cjs
const fs = require('fs');
const path = require('path');
const { Resvg } = require('@resvg/resvg-js');

const root = path.resolve(__dirname, '..');
const svgPath = path.join(root, 'build', 'appicon.svg');
const svg = fs.readFileSync(svgPath);
const render = (size) => new Resvg(svg, { fitTo: { mode: 'width', value: size } }).render().asPng();

function ico(sizes) {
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
    entries.writeUInt16LE(1, e + 4);
    entries.writeUInt16LE(32, e + 6);
    entries.writeUInt32LE(pngs[i].length, e + 8);
    entries.writeUInt32LE(offset, e + 12);
    offset += pngs[i].length;
  });
  return Buffer.concat([header, entries, ...pngs]);
}

fs.writeFileSync(path.join(root, 'build', 'appicon.png'), render(1024));
fs.writeFileSync(path.join(root, 'build', 'windows', 'icon.ico'), ico([16, 24, 32, 48, 64, 128, 256]));

const pub = path.join(root, 'frontend', 'public');
fs.mkdirSync(pub, { recursive: true });
fs.copyFileSync(svgPath, path.join(pub, 'favicon.svg'));
fs.writeFileSync(path.join(pub, 'favicon.ico'), ico([16, 32, 48]));
fs.writeFileSync(path.join(pub, 'apple-touch-icon.png'), render(180));
console.log('ok: build/appicon.png, build/windows/icon.ico, frontend/public/{favicon.svg,favicon.ico,apple-touch-icon.png}');
