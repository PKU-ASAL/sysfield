import { useRef, useState } from "react";
import { Failure } from "./page";
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
  AlertDialogAction,
} from "@/components/ui/alert-dialog";

// Mount outside menus/tables so closing the trigger cannot unmount a request.
export function ActionConfirmation({
  title,
  description,
  action,
  onClose,
  disabled = false,
}: {
  title: string;
  description: string;
  action: () => Promise<void>;
  onClose: () => void;
  disabled?: boolean;
}) {
  const busy = useRef(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  return (
    <AlertDialog
      open
      onOpenChange={(open) => {
        if (!open && !busy.current) onClose();
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {error && <Failure error={error} />}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>取消</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={pending || disabled}
            onClick={async () => {
              if (busy.current || disabled) return;
              busy.current = true;
              setPending(true);
              setError(undefined);
              try {
                await action();
                onClose();
              } catch (cause) {
                setError(
                  cause instanceof Error ? cause : new Error(String(cause)),
                );
              } finally {
                busy.current = false;
                setPending(false);
              }
            }}
          >
            {pending ? "处理中…" : "确认"}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
