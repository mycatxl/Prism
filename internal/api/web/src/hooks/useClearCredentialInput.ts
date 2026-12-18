import { useCallback, useLayoutEffect, useRef } from "react";

export function useClearCredentialInput(value: string) {
  const inputRef = useRef<HTMLInputElement>(null);
  const clearInput = useCallback(() => {
    const input = inputRef.current;
    if (input) {
      input.value = "";
      input.removeAttribute("value");
    }
  }, []);
  useLayoutEffect(() => {
    const input = inputRef.current;
    // StrictMode clears once during its development-only effect replay.
    if (input && input.value !== value) input.value = value;
    return clearInput;
  }, [clearInput, value]);
  return [inputRef, clearInput] as const;
}
