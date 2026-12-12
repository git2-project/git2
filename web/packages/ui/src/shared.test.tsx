import { ApiError } from "@git2/api";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Await, describeError, ErrorView, fileSize, timeAgo } from "./index";

describe("format", () => {
  const now = Date.parse("2026-12-07T12:00:00Z");
  it("says how long ago", () => {
    expect(timeAgo("2026-12-07T11:59:30Z", now)).toBe("30 seconds ago");
    expect(timeAgo("2026-12-04T12:00:00Z", now)).toBe("3 days ago");
    expect(timeAgo("2025-12-07T12:00:00Z", now)).toBe("last year");
  });
  it("formats sizes", () => {
    expect(fileSize(512)).toBe("512 B");
    expect(fileSize(1434)).toBe("1.4 KiB");
    expect(fileSize(3.2 * 1024 * 1024)).toBe("3.2 MiB");
  });
});

describe("errors", () => {
  it("never says whether a hidden resource exists, nor shows a fault's text", () => {
    expect(describeError(new ApiError(404, "repository not found"), "No such repository.")).toBe("No such repository.");
    expect(describeError(new ApiError(404, "x"))).toBe("Not found.");
    expect(describeError(new ApiError(0, "x"))).toMatch(/could not be reached/);
    expect(describeError(new ApiError(503, "git service unavailable"))).toMatch(/Something went wrong/);
    expect(describeError(new ApiError(400, "page_size must be between 1 and 100"))).toBe(
      "page_size must be between 1 and 100",
    );
    expect(describeError(new TypeError("boom"))).toMatch(/Something went wrong/);
  });

  it("lets an app write its own texts", () => {
    render(<ErrorView error={new ApiError(403, "forbidden")} describe={() => "Your account has no admin role."} />);
    expect(screen.getByRole("alert")).toHaveTextContent("Your account has no admin role.");
  });

  it("waits, then shows the data or the error", () => {
    const { rerender } = render(<Await state={{ status: "loading" }}>{(n: number) => <p>{n}</p>}</Await>);
    expect(screen.getByRole("status")).toHaveTextContent("Loading…");
    rerender(<Await state={{ status: "ok", data: 7 }}>{(n: number) => <p>got {n}</p>}</Await>);
    expect(screen.getByText("got 7")).toBeInTheDocument();
    rerender(
      <Await state={{ status: "error", error: new ApiError(404, "x") }} notFound="Gone.">
        {(n: number) => <p>{n}</p>}
      </Await>,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Gone.");
  });
});
