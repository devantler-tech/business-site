/** Every element in a parsed page, in document order. @param {import('parse5').DefaultTreeAdapterMap['node']} node @returns {import('parse5').DefaultTreeAdapterMap['element'][]} */
export const all = node => [...("tagName" in node ? [node] : []),...("childNodes" in node ? node.childNodes.flatMap(all) : [])];
/** @param {import('parse5').DefaultTreeAdapterMap['element']} node @param {string} name */
export const attr = (node,name) => node.attrs.find(item => item.name === name)?.value;
