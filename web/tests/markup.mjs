// Markup readers for the Journal output checks. They stay separate from the readers in
// src/data/journal-reading.mjs, so a fault there cannot also hide itself from these checks.
/** @typedef {{nodeName:string,tagName?:string,value?:string,attrs?:{name:string,value:string}[],childNodes?:MarkupNode[],parentNode?:MarkupNode|null}} MarkupNode */
/** @param {MarkupNode} node @returns {MarkupNode[]} */
export const all = node => [node, ...(node.childNodes ?? []).flatMap(all)];
/** @param {MarkupNode|undefined} node @param {string} name */
export const attr = (node, name) => node?.attrs?.find(item => item.name === name)?.value;
/** @param {MarkupNode} node @param {string} name */
export const hasClass = (node, name) => (attr(node, "class") ?? "").split(/\s+/).includes(name);
