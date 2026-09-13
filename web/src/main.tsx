import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./index.css";
import AdminApp from "./app/AdminApp";
import ContestantApp from "./app/ContestantApp";

// 主题初始化：默认深色（cyberfield 深色科技风），localStorage 覆盖为 light 时用浅色。
if (localStorage.getItem("cyberfield_theme") !== "light") {
  document.documentElement.classList.add("dark");
}

// URL 分流：/admin 是管理控制台，/ 是选手门户。nginx try_files 已把非文件请求
// 回退到 index.html，前端据此按路径渲染对应入口。
const isAdmin = window.location.pathname.startsWith("/admin");

createRoot(document.getElementById("root")!).render(
  <StrictMode>{isAdmin ? <AdminApp /> : <ContestantApp />}</StrictMode>,
);
