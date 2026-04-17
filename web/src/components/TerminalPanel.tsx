"use client";

import { useEffect, useRef } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { WebLinksAddon } from "@xterm/addon-web-links";
import "@xterm/xterm/css/xterm.css";

interface TerminalPanelProps {
  sessionId: string | null;
  wsRef: React.MutableRefObject<WebSocket | null>;
}

export default function TerminalPanel({ sessionId, wsRef }: TerminalPanelProps) {
  const termRef = useRef<HTMLDivElement>(null);
  const xtermRef = useRef<Terminal | null>(null);
  const fitAddonRef = useRef<FitAddon | null>(null);

  // Initialize xterm.js
  useEffect(() => {
    if (!termRef.current) return;

    const term = new Terminal({
      cursorBlink: true,
      fontSize: 14,
      fontFamily: 'Menlo, Monaco, "Courier New", monospace',
      theme: {
        background: "#0c0c0c",
        foreground: "#d4d4d4",
        cursor: "#528bff",
        selectionBackground: "#264f78",
        black: "#0c0c0c",
        red: "#ff5f5f",
        green: "#5fff5f",
        yellow: "#ffff5f",
        blue: "#5f5fff",
        magenta: "#ff5fff",
        cyan: "#5fffff",
        white: "#d4d4d4",
      },
      allowProposedApi: true,
    });

    const fitAddon = new FitAddon();
    const webLinksAddon = new WebLinksAddon();

    term.loadAddon(fitAddon);
    term.loadAddon(webLinksAddon);
    term.open(termRef.current);

    fitAddon.fit();

    xtermRef.current = term;
    fitAddonRef.current = fitAddon;

    // Handle resize
    const handleResize = () => {
      if (fitAddonRef.current) {
        try {
          fitAddonRef.current.fit();
        } catch {}
      }
    };

    const resizeObserver = new ResizeObserver(handleResize);
    resizeObserver.observe(termRef.current);

    // Handle user input → send to WebSocket
    term.onData((data) => {
      if (wsRef.current?.readyState === WebSocket.OPEN) {
        wsRef.current.send(JSON.stringify({ type: "input", data }));
      }
    });

    // Handle terminal resize → notify WebSocket
    term.onResize(({ rows, cols }) => {
      if (wsRef.current?.readyState === WebSocket.OPEN) {
        wsRef.current.send(JSON.stringify({ type: "resize", rows, cols }));
      }
    });

    return () => {
      resizeObserver.disconnect();
      term.dispose();
      xtermRef.current = null;
      fitAddonRef.current = null;
    };
  }, []);

  // Wire WebSocket output → xterm
  useEffect(() => {
    if (!sessionId || !wsRef.current) return;

    const ws = wsRef.current;
    const handleMessage = (e: MessageEvent) => {
      if (xtermRef.current) {
        try {
          const msg = JSON.parse(e.data);
          if (msg.type === "output" && msg.data) {
            xtermRef.current.write(msg.data);
          }
        } catch {
          // Raw text output
          xtermRef.current.write(e.data);
        }
      }
    };

    ws.addEventListener("message", handleMessage);
    return () => {
      ws.removeEventListener("message", handleMessage);
    };
  }, [sessionId]);

  if (!sessionId) {
    return (
      <div className="flex-1 flex items-center justify-center text-zinc-600">
        <div className="text-center">
          <div className="text-4xl mb-4 opacity-30">&gt;_</div>
          <p className="text-sm">Select or create a session to begin</p>
        </div>
      </div>
    );
  }

  return (
    <div className="flex-1 h-full p-0 m-0" ref={termRef} />
  );
}
