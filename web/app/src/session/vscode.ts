// vscodeLink and vscodiumLink open session id's studio in VS Code or
// VSCodium through the Jam extension (web/vscode; metafore/books/architecture/usage/jam/vscode.md).
// jam names the Jam to open it from: this app's own origin.
const link = (scheme: string, id: string, jam: string) =>
  `${scheme}://aethons.jam/session/${encodeURIComponent(id)}?jam=${encodeURIComponent(jam)}`;
export const vscodeLink = (id: string, jam = location.origin) => link("vscode", id, jam);
export const vscodiumLink = (id: string, jam = location.origin) => link("vscodium", id, jam);
