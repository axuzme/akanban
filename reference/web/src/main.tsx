import { createRoot } from "react-dom/client";
import { BoardClient } from "./api/client";
import { Board } from "./components/Board";
import "./styles.css";

const root = document.getElementById("root");
if (!root) throw new Error("elemento #root ausente em index.html");
const boardId = new URLSearchParams(location.search).get("board") ?? "seed-board";
createRoot(root).render(<Board client={new BoardClient()} boardId={boardId} />);
