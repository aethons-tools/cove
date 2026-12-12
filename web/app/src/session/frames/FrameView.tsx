import { useEffect, type ReactNode } from "react";
import { useFrame } from "./useFrame";
import "./frames.css";

// FrameView is a framed view with its bar: lead (e.g. a back button), the
// status, Reload (reload), and Open in new tab (the mint's plain URL, else
// open). The iframe is keyed by mint, so a replaced frame is a new element
// and its late messages fail the source check. onMessage hears each message
// from this view's current frame (event.source), and from nowhere else.
export function FrameView({ sid, name, open, lead, reload, onMessage }: {
  sid: string; name: string; open?: string; lead?: ReactNode; reload?: boolean; onMessage?: (e: MessageEvent) => void;
}) {
  const { src, seq, status, reopen, open: minted, frame, start, loaded } = useFrame(sid, name);
  useEffect(() => {
    if (!onMessage) return;
    const on = (e: MessageEvent) => {
      const w = frame.current?.contentWindow;
      if (w && e.source === w) onMessage(e);
    };
    window.addEventListener("message", on);
    return () => window.removeEventListener("message", on);
  }, [frame, onMessage]);
  const href = minted || (open && /^https?:\/\//i.test(open) ? open : "");
  return (
    <div className="st-box">
      <div className="st-bar">
        {lead}
        <span className="st-status">{status}{reopen && <button type="button" className="st-reopen" onClick={start}>Reopen this view</button>}</span>
        <span style={{ flex: 1 }} />
        {reload && <button type="button" className="st-reload" onClick={start}>Reload</button>}
        {href && <a className="st-open" href={href} target="_blank" rel="noopener">Open in new tab</a>}
      </div>
      <div className="st-frame">
        {src && (
          <iframe key={seq} ref={frame} className="st-iframe" title={name} src={src}
            allow="clipboard-read; clipboard-write" referrerPolicy="origin" onLoad={loaded} />
        )}
      </div>
    </div>
  );
}
