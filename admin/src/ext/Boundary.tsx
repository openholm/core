import { Component } from "react";
import type { ErrorInfo, ReactNode } from "react";

interface Props {
  // What shows instead of the children once one of them threw.
  fallback: (error: Error) => ReactNode;
  children: ReactNode;
}

// Keeps a failing extension to its own part of the page: the rest of the admin goes on working.
export class Boundary extends Component<Props, { error: Error | null }> {
  state = { error: null as Error | null };

  static getDerivedStateFromError(error: unknown) {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }

  componentDidCatch(error: unknown, info: ErrorInfo) {
    console.error("admin extension failed", error, info.componentStack);
  }

  render() {
    return this.state.error ? this.props.fallback(this.state.error) : this.props.children;
  }
}
