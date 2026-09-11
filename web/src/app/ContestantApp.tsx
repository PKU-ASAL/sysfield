import { ToastProvider } from "../components/toast";
import ContestantView from "../views/contestant";

export default function ContestantApp() {
  return (
    <ToastProvider>
      <div className="min-h-screen">
        <header className="border-b bg-card">
          <div className="mx-auto flex max-w-4xl items-center gap-3 px-6 py-3">
            <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-primary text-primary-foreground">&#9876;</div>
            <div>
              <div className="text-sm font-semibold">CyberField</div>
              <div className="text-xs text-muted-foreground">选手门户</div>
            </div>
          </div>
        </header>
        <main className="mx-auto max-w-4xl px-6 py-6">
          <ContestantView />
        </main>
      </div>
    </ToastProvider>
  );
}
