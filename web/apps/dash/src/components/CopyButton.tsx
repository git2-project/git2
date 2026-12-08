import { useEffect, useRef, useState } from "react";

// CopyButton copies text to the clipboard and says "Copied" for a moment.
export function CopyButton({ text, label = "Copy" }: { text: string; label?: string }) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>();
  useEffect(() => () => clearTimeout(timer.current), []);

  const copy = () => {
    void navigator.clipboard?.writeText(text).then(() => {
      setCopied(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 1500);
    });
  };
  return (
    <button type="button" className="g2-button" onClick={copy}>
      {copied ? "Copied" : label}
    </button>
  );
}
