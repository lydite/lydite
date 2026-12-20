import { severities } from "@lydite/sdk";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { SeverityPill } from "./SeverityPill.tsx";

afterEach(cleanup);

describe("SeverityPill", () => {
  it.each(severities)("names the %s level in its label", (severity) => {
    render(<SeverityPill severity={severity} />);
    expect(screen.getByText(severity)).toBeTruthy();
  });

  it("labels an unrated finding with the tool's own word when it gave one", () => {
    render(<SeverityPill severity="unrated" word="vulnerability" />);
    expect(screen.getByText("unrated (vulnerability)")).toBeTruthy();
  });

  it("labels an unrated finding with no word as unrated", () => {
    render(<SeverityPill severity="unrated" />);
    expect(screen.getByText("unrated")).toBeTruthy();
  });
});
