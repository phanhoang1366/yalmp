const full = new Intl.DateTimeFormat(undefined, {
  year: "numeric",
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  fractionalSecondDigits: 3,
  timeZoneName: "short",
});
export const local = (t: number) => full.format(t);
export const zone = full.resolvedOptions().timeZone;
export function axis(from: number, to: number) {
  const span = to - from;
  const across = new Date(from).toDateString() !== new Date(to).toDateString();
  return new Intl.DateTimeFormat(undefined, {
    ...(across ? ({ month: "short", day: "numeric" } as const) : {}),
    ...(span <= 86400000
      ? ({ hour: "2-digit", minute: "2-digit", hourCycle: "h23" } as const)
      : {}),
    ...(span <= 60000 ? ({ second: "2-digit" } as const) : {}),
  });
}
