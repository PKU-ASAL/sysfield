import { useState } from "react";
import { Link } from "react-router-dom";
import { MoreHorizontal, RotateCcw, Eye } from "lucide-react";
import { adminApi } from "../../lib/api";
import { notify } from "../../lib/notify";
import { Failure } from "../../components/page";
import { Button } from "../../components/ui/button";
import { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem } from "../../components/ui/dropdown-menu";
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } from "../../components/ui/dialog";

export function EnvironmentActions({ id, label, onReset }: { id: string; label: string; onReset: () => void }) {
  const [open, setOpen] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  return <>
    <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
      <DropdownMenuTrigger render={<Button variant="ghost" size="icon" aria-label={`${label}的更多操作`} onClick={(event) => { event.preventDefault(); event.stopPropagation(); setMenuOpen((value) => !value); }}><MoreHorizontal /></Button>} />
      <DropdownMenuContent align="end"><DropdownMenuGroup>
        <DropdownMenuItem render={<Link to={encodeURIComponent(id)} />}><Eye />查看详情</DropdownMenuItem>
        <DropdownMenuItem onClick={() => { setMenuOpen(false); setError(undefined); setOpen(true); }}><RotateCcw />重置环境</DropdownMenuItem>
      </DropdownMenuGroup></DropdownMenuContent>
    </DropdownMenu>
    <Dialog open={open} onOpenChange={v => !pending && setOpen(v)}>
      <DialogContent><DialogHeader><DialogTitle>重置环境？</DialogTitle><DialogDescription>将重置 {label}，推进环境代次并撤销现有接入。其他队伍的环境不受影响。</DialogDescription></DialogHeader>
        {error && <Failure error={error} />}
        <DialogFooter><Button variant="outline" disabled={pending} onClick={() => setOpen(false)}>取消</Button><Button variant="destructive" disabled={pending} onClick={async () => {
          setPending(true); setError(undefined);
          try { await adminApi.post(`/v1/assignments/${encodeURIComponent(id)}/reset`); setOpen(false); onReset(); notify("环境重置已受理"); }
          catch (e) { setError(e instanceof Error ? e : new Error(String(e))); }
          finally { setPending(false); }
        }}>{pending ? "重置中…" : "确认重置"}</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </>;
}
