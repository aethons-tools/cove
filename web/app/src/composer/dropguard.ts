// guardFileDrops keeps a file dropped anywhere but a drop target from
// opening in the browser, which navigates away from the app (and a draft).
// A drop target (the composer) handles the event first and keeps its own
// drop effect; anywhere else a file drag shows no drop. Only file drags are
// touched, so dragging tabs, rail rows or pages still works. It returns the
// undo.
export function guardFileDrops(doc: Document): () => void {
  const guard = (e: DragEvent) => {
    if (!e.dataTransfer?.types.includes("Files") || e.defaultPrevented) return;
    e.preventDefault();
    if (e.type === "dragover") e.dataTransfer.dropEffect = "none";
  };
  doc.addEventListener("dragover", guard);
  doc.addEventListener("drop", guard);
  return () => {
    doc.removeEventListener("dragover", guard);
    doc.removeEventListener("drop", guard);
  };
}
