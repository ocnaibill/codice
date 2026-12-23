import { useState } from 'react';

/** A command to run on the server, with a button that copies it. */
export function CopyCommand({ label, command }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(command);
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    } catch {
      // No clipboard (an address that is not secure): the command stays selectable on screen.
      setCopied(false);
    }
  };
  return (
    <div className="flex flex-col gap-1">
      <span className="text-[11px] uppercase tracking-wide text-ink-soft">{label}</span>
      <div className="flex items-stretch gap-2">
        <input
          readOnly
          value={command}
          aria-label={label}
          onFocus={(event) => event.target.select()}
          className="min-w-0 flex-1 rounded bg-surface px-3 py-2 font-mono text-[12px] text-ink outline-none"
        />
        <button
          type="button"
          onClick={copy}
          aria-label={`Copiar ${label.toLowerCase()}`}
          className="shrink-0 rounded bg-surface-alt px-3 text-[12px] font-medium text-ink hover:brightness-95"
        >
          {copied ? 'Copiado' : 'Copiar'}
        </button>
      </div>
    </div>
  );
}
