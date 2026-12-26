const formatter = (timeZone?: string) =>
  new Intl.DateTimeFormat(undefined, {
    timeZone,
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    fractionalSecondDigits: 3,
    timeZoneName: "short",
  });
const full = formatter();
export const local = (t: number) => full.format(t);
export const zone = full.resolvedOptions().timeZone;
export function siteClock(name?: string) {
  let f = full;
  try {
    if (name) f = formatter(name);
  } catch {
    f = full;
  }
  const time = new Intl.DateTimeFormat(undefined, {
    timeZone: f.resolvedOptions().timeZone,
    hourCycle: "h23",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    timeZoneName: "short",
  });
  return {
    zone: f.resolvedOptions().timeZone,
    time: (t: number) => time.format(t),
    stamp: (t: number) => f.format(t),
  };
}
export type Clock = ReturnType<typeof siteClock>;
export function axis(from: number, to: number, timeZone?: string) {
  const span = to - from;
  const date = new Intl.DateTimeFormat(undefined, { timeZone });
  const across = date.format(from) !== date.format(to);
  return new Intl.DateTimeFormat(undefined, {
    timeZone,
    ...(across ? ({ month: "short", day: "numeric" } as const) : {}),
    ...(span <= 86400000
      ? ({ hour: "2-digit", minute: "2-digit", hourCycle: "h23" } as const)
      : {}),
    ...(span <= 60000 ? ({ second: "2-digit" } as const) : {}),
  });
}
