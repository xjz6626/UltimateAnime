import { readFileSync, existsSync } from 'node:fs';
import { createRenderer, nextTick, h } from 'vue';
import { parse, compileScript } from '@vue/compiler-sfc';

// Compile the actual SFC templates and exercise Vue's event/patch lifecycle.
// The host is in-memory: these tests don't claim to check browser layout.
function compileComponent(url) {
  const { descriptor } = parse(readFileSync(url, 'utf8'), { filename: url.pathname });
  let { content } = compileScript(descriptor, {
    id: url.pathname, inlineTemplate: true,
    templateOptions: { compilerOptions: { hoistStatic: false } },
  });
  content = content.replace(/from (['"])([^'"]+)\1/g, (_all, _quote, specifier) => {
    let resolved = specifier.startsWith('.') ? new URL(specifier, url).href : import.meta.resolve(specifier);
    if (specifier.startsWith('.') && !existsSync(new URL(resolved))) resolved += '.js';
    if (resolved.endsWith('.vue')) resolved = compileComponent(new URL(resolved));
    return `from ${JSON.stringify(resolved)}`;
  });
  return `data:text/javascript;base64,${Buffer.from(content).toString('base64')}`;
}

export async function mountComponent(relativePath, api) {
  const component = (await import(compileComponent(new URL(relativePath, import.meta.url)))).default;
  const events = new Map(), windowEvents = new Map(), warnings = [], errors = [];
  const subscribe = (map, name, callback) => {
    if (!map.has(name)) {
      const callbacks = new Set();
      const dispatch = (...args) => { for (const listener of callbacks) listener(...args); };
      dispatch.callbacks = callbacks; map.set(name, dispatch);
    }
    map.get(name).callbacks.add(callback);
    return () => { const dispatch = map.get(name); dispatch?.callbacks.delete(callback); if (!dispatch?.callbacks.size) map.delete(name); };
  };
  globalThis.window = {
    addEventListener: (name, callback) => subscribe(windowEvents, name, callback),
    removeEventListener: (name, callback) => { const dispatch = windowEvents.get(name); dispatch?.callbacks.delete(callback); if (!dispatch?.callbacks.size) windowEvents.delete(name); },
    matchMedia: () => ({ matches: false }),
    go: { main: { App: api } }, runtime: { EventsOn: (name, callback) => subscribe(events, name, callback) },
  };
  globalThis.alert = () => {};
  globalThis.document = { activeElement: null };
  const node = (type, text = '') => ({
    type, text, querySelector: () => null, addEventListener() {}, props: {}, children: [], parent: null,
    get options() { return this.children.filter(child => child.type === 'option'); },
  });
  const remove = child => {
    if (child.parent) child.parent.children = child.parent.children.filter(item => item !== child);
    child.parent = null;
  };
  const renderer = createRenderer({
    createElement: type => node(type), createText: text => node('#text', text), createComment: () => node('#comment'),
    setText: (el, text) => { el.text = text; },
    setElementText: (el, text) => { el.text = text; el.children = []; },
    patchProp: (el, key, _old, value) => { el.props[key] = value; if (key === 'value') el._value = value; },
    insert: (child, parent, anchor) => {
      remove(child); child.parent = parent;
      const index = parent.children.indexOf(anchor);
      if (index < 0) parent.children.push(child); else parent.children.splice(index, 0, child);
    },
    remove, parentNode: el => el.parent,
    nextSibling: el => el.parent?.children[el.parent.children.indexOf(el) + 1],
  });
  const root = node('root'), app = renderer.createApp(component);
  app.component('router-link', { props: ['to'], setup: (props, { slots }) => () => h('a', { href: props.to }, slots.default?.()) });
  app.config.warnHandler = message => warnings.push(message);
  app.config.errorHandler = error => errors.push(error);
  app.mount(root);
  const flush = async () => { await new Promise(setImmediate); await nextTick(); };
  await flush();
  const text = (el = root) => el.text + el.children.map(text).join('');
  const find = (predicate, el = root) => predicate(el) ? el : el.children.map(child => find(predicate, child)).find(Boolean);
  return { root, events, windowEvents, warnings, errors, flush, text, find,
    button: label => find(el => el.type === 'button' && text(el).trim() === label),
    dispose: () => app.unmount() };
}
