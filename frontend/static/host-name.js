export function shortNode(node) {
  if (!node || node.includes(":") || /^\d{1,3}(?:\.\d{1,3}){3}$/.test(node)) return node;
  return node.split(".", 1)[0];
}
