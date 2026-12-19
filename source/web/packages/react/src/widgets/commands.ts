// commands are the commands lydite writes a report document for, in the order
// a reader finds them: the order the pull-request comment's concerns follow.
// commands.test.ts holds the list against the Go side that declares it.
export const commands = ["review", "scan", "test", "mutation"] as const;

export type Command = (typeof commands)[number];
