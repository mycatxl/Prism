import { ChevronDown } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import { cn } from "../../lib/cn";
import { ControlButton } from "./Primitives";

/** An inline section that keeps optional content within its parent surface. */
export function Disclosure({ title, meta, defaultOpen = false, open: controlledOpen, onOpenChange, className, children }: {
  title: ReactNode;
  meta?: ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
  children: ReactNode;
}) {
  const bodyID = useId();
  const [internalOpen, setInternalOpen] = useState(defaultOpen);
  const open = controlledOpen ?? internalOpen;
  return (
    <div className={cn("workspace-disclosure", className)}>
      <ControlButton
        id={bodyID + "-trigger"}
        variant="ghost"
        className="workspace-disclosure__trigger"
        aria-expanded={open}
        aria-controls={bodyID}
        onPress={() => {
          if (controlledOpen === undefined) setInternalOpen(!open);
          onOpenChange?.(!open);
        }}
      >
        <span className="workspace-disclosure__title">{title}</span>
        {meta ? <span className="workspace-disclosure__meta">{meta}</span> : null}
        <ChevronDown size={16} aria-hidden />
      </ControlButton>
      <div id={bodyID} role="region" className="workspace-disclosure__body" hidden={!open} aria-labelledby={bodyID + "-trigger"}>
        {children}
      </div>
    </div>
  );
}
