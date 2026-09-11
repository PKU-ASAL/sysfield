import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./index.css";
import AdminApp from "./app/AdminApp";
import ContestantApp from "./app/ContestantApp";

// URL 分流：/admin 是管理控制台，/ 是选手门户。nginx try_files 已把非文件请求
// 回退到 index.html，前端据此按路径渲染对应入口。
const isAdmin = window.location.pathname.startsWith("/admin");

createRoot(document.getElementById("root")!).render(
  <StrictMode>{isAdmin ? <AdminApp /> : <ContestantApp />}</StrictMode>,
);
