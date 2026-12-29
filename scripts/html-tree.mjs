/** Walk the parsed document in source order. @param {any} node @returns {any[]} */
export function htmlNodes(node) {
  return [node, ...(node.childNodes ?? []).flatMap(htmlNodes)];
}

/** Read an attribute when the node has one. @param {any} node @param {string} name */
export function htmlAttribute(node, name) {
  return node.attrs?.find((/** @type {any} */ item) => item.name === name)?.value;
}
