import * as k from "./vendor/iso-kit.mjs";
import * as A from "./vendor/audit.mjs";

// Each shape is recorded by the same helper that draws it. Engraving belongs
// to its host solid, so painter order cannot lift a seam above another part.
export function buildFigure() {
  const width = 900,
    height = 500;
  const base = { x: -168, y: -57, w: 336, d: 138, r: 7 };
  const P = k.fitProjection(
    [
      ...k.boxCorners(base, -19, 0),
      [-145, -40, 43],
      [-25, -37, 77],
      [75, -37, 69],
      [151, -40, 63],
    ],
    width,
    height,
    { pad: 28, azimuth: 63, elevation: 38 },
  );
  const R = A.recorder(P);
  const line = (d, tone = "lo", free = false) => k.lineSvg(d, { tone, free });
  const dot = (point, size = 0.5) => k.dotsSvg([k.iso(point, P)], { size });
  const screws = (plan, z, inset = 3) =>
    k
      .corners(plan, inset)
      .map(
        ([x, y]) =>
          line(k.ring(x, y, 1.1, z, P, 16), "lo") + dot([x, y, z], 0.45),
      )
      .join("");
  const labels = (plan, z) =>
    [0, 1, 2]
      .map((n) =>
        line(
          k.lineOnTop(
            [plan.x + 4, plan.y + 5 + n * 3],
            [plan.x + plan.w - 4 - n * 2, plan.y + 5 + n * 3],
            z,
            P,
          ),
          "lo",
          true,
        ),
      )
      .join("");

  function slab(
    piece,
    name,
    x,
    y,
    w,
    d,
    z,
    h,
    {
      r = 1,
      tone = "mid",
      bevel = 0.4,
      inner = "",
      lit = false,
      move = [0, 0, 0],
      ground = false,
      seam = false,
    } = {},
  ) {
    const plan = { x, y, w, d, r };
    const shape = R.solid(A.slab(plan, z, h, { name, ground }, 5));
    const svg = k.solidSvg(k.slabOf(plan, z, h, P, 5, Math.min(bevel, h / 2)), {
      tone,
      lit,
      inner:
        inner +
        (seam ? line(k.sideSeam(plan, z + h * 0.7, P, 5), "faint") : ""),
    });
    R.put({
      name,
      piece,
      at: [x + w / 2, y + d / 2, z + h / 2],
      move,
      svg,
      shapes: [shape],
    });
  }
  function cylinder(
    piece,
    name,
    x,
    y,
    radius,
    z,
    h,
    { ground = false, inner = "", tone = "mid" } = {},
  ) {
    R.put({
      name,
      piece,
      at: [x, y, z + h / 2],
      shapes: [R.solid(A.cylinder(x, y, radius, z, h, { name, ground }))],
      svg: k.solidSvg(k.cylinder(x, y, radius, z, h, P, 32, 0.3), {
        tone,
        inner,
      }),
    });
  }
  for (const [i, [x, y]] of k.corners(base, 14).entries()) {
    cylinder("bed", `foot.${i}`, x, y, 6, -19, 5, {
      ground: true,
      tone: "lo",
      inner: line(k.sideArc(x, y, 6, -17, P), "lo"),
    });
  }
  slab("bed", "base", base.x, base.y, base.w, base.d, -14, 14, {
    r: base.r,
    tone: "lo",
    bevel: 1.4,
    seam: true,
    inner:
      line(k.planOutline(k.insetPlan(base, 4), 0, P, 5), "faint") +
      screws(base, 0, 9),
  });
  for (const y of [42, 59])
    slab("bed", `rail.${y}`, -151, y, 302, 3, 0, 3, {
      r: 0.6,
      inner: dot([-147, y + 1.5, 3]) + dot([147, y + 1.5, 3]),
    });
  for (const x of [-156, 151])
    slab("bed", `rail.stop.${x}`, x, 40, 5, 24, 0, 6, {
      inner: dot([x + 2.5, 43, 6]) + dot([x + 2.5, 61, 6]),
    });
  const scale = { x: -151, y: 69, w: 302, d: 5, r: 1 };
  const ticks = k.topTicks(-146, 146, 5, 5, 69, 0.7, [1.5, 3], P);
  slab("bed", "ruler", scale.x, scale.y, scale.w, scale.d, 0, 0.7, {
    r: 1,
    tone: "lo",
    inner: line(ticks.minor) + line(ticks.major, "mid"),
  });
  const nameplate = { x: -149, y: 24, w: 48, d: 9, r: 1 };
  slab(
    "bed",
    "nameplate",
    nameplate.x,
    nameplate.y,
    nameplate.w,
    nameplate.d,
    0,
    0.7,
    {
      inner:
        k.faceTextSvg(k.topMatrix([-125, 29], 0.7, P, "x"), "CF / FIELD", {
          size: 2.8,
          tone: "mid",
          anchor: "middle",
        }) +
        dot([-146, 28.5, 0.7]) +
        dot([-104, 28.5, 0.7]),
    },
  );
  const move = [250, 0, 0];
  for (const y of [42, 59])
    slab("carriage", `carriage.shoe.${y}`, -139, y, 28, 3, 3, 2, {
      r: 0.5,
      move,
    });
  slab("carriage", "carriage.sled", -141, 41, 32, 22, 5, 4, {
    r: 2,
    bevel: 0.7,
    move,
    inner: screws({ x: -141, y: 41, w: 32, d: 22 }, 9, 3),
  });
  slab("carriage", "carriage.card", -135, 46, 20, 12, 9, 0.7, {
    r: 0.5,
    lit: true,
    tone: "hi",
    move,
    inner: labels({ x: -136, y: 42, w: 22 }, 9.7),
  });

  // 1. A card magazine: the three cards illustrate distinct identity levels.
  slab("identity", "identity.base", -145, -40, 39, 54, 0, 3, {
    r: 2,
    tone: "lo",
  });
  slab("identity", "identity.left", -145, -40, 3, 54, 3, 23);
  slab("identity", "identity.right", -109, -40, 3, 54, 3, 23);
  slab("identity", "identity.back", -142, -40, 33, 3, 3, 23);
  for (const [i, h] of [27, 32, 37].entries()) {
    const x = -139 + i * 11;
    slab("identity", `identity.card.${i}`, x, -33, 6, 39, 3, h, {
      r: 0.8,
      tone: "hi",
      bevel: 0.3,
      inner: line(
        k.planOutline({ x: x + 1, y: -30, w: 4, d: 32, r: 0.5 }, 3 + h, P),
        "lo",
      ),
    });
    slab("identity", `identity.tab.${i}`, x + 1, -32, 4, 7, 3 + h, 0.8, {
      r: 0.5,
      tone: "lo",
    });
  }
  // 2. A sealed journal recorder with a paper output and a knurled control.
  slab("intent", "intent.base", -96, -40, 40, 54, 0, 3, { r: 2, tone: "lo" });
  const printer = { x: -94, y: -38, w: 36, d: 48, r: 2 };
  slab(
    "intent",
    "intent.body",
    printer.x,
    printer.y,
    printer.w,
    printer.d,
    3,
    29,
    { r: 2, tone: "hi", seam: true, inner: screws(printer, 32) },
  );
  slab("intent", "intent.lid", -91, -35, 30, 27, 32, 2, {
    r: 1.5,
    inner: line(
      k.planOutline({ x: -87, y: -31, w: 22, d: 3, r: 1 }, 34, P),
      "mid",
    ),
  });
  const paper = { x: -87, y: -27, w: 22, d: 17, r: 0.4 };
  slab("intent", "intent.paper", paper.x, paper.y, paper.w, paper.d, 34, 0.4, {
    r: 0.4,
    tone: "hi",
    inner: labels(paper, 34.4),
  });
  cylinder("intent", "intent.knob", -65, 3, 3.5, 32, 4, {
    inner:
      line(k.knurl(-65, 3, 3.5, 32, 36, 24, P, 0), "lo") +
      line(k.lineOnTop([-65, 3], [-61.5, 3], 36, P), "mid", "start"),
  });

  // 3. A press gantry, whose output is a resource cartridge in a seated tray.
  slab("runtime", "runtime.base", -48, -40, 45, 54, 0, 4, {
    r: 2,
    tone: "lo",
    inner: screws({ x: -48, y: -40, w: 45, d: 54 }, 4),
  });
  for (const x of [-45, -10])
    slab("runtime", `runtime.post.${x}`, x, -36, 5, 8, 4, 55, {
      inner: line(
        k.sideSeam({ x, y: -36, w: 5, d: 8, r: 1 }, 14, P, 5),
        "faint",
      ),
    });
  slab("runtime", "runtime.beam", -45, -36, 40, 8, 59, 7, {
    tone: "hi",
    inner: screws({ x: -45, y: -36, w: 40, d: 8 }, 66, 2),
  });
  slab("runtime", "runtime.motor", -31, -36, 12, 8, 66, 9, { seam: true });
  slab("runtime", "runtime.rod", -27, -34, 4, 4, 34, 25, {
    r: 0.5,
    tone: "hi",
  });
  slab("runtime", "runtime.head", -34, -37, 18, 12, 28, 6, {
    inner: screws({ x: -34, y: -37, w: 18, d: 12 }, 34, 2),
  });
  slab("runtime", "runtime.tray", -40, -20, 29, 27, 4, 2, { tone: "lo" });
  const cartridge = { x: -37, y: -17, w: 23, d: 21, r: 1 };
  slab(
    "runtime",
    "runtime.cartridge",
    cartridge.x,
    cartridge.y,
    cartridge.w,
    cartridge.d,
    6,
    10,
    {
      tone: "hi",
      seam: true,
      inner: [0, 1, 2, 3]
        .map((i) =>
          line(
            k.planOutline(
              { x: -33 + i * 4, y: -13, w: 1.3, d: 12, r: 0.6 },
              16,
              P,
            ),
            "lo",
          ),
        )
        .join(""),
    },
  );

  // 4. A physical barrier. Authorization is its own mechanism after creation.
  slab("access", "access.base", 5, -40, 39, 54, 0, 3, { r: 2, tone: "lo" });
  for (const x of [8, 37])
    slab("access", `access.post.${x}`, x, -30, 4, 8, 3, 39);
  slab("access", "access.beam", 8, -30, 33, 8, 42, 5, { tone: "hi" });
  for (const x of [17, 23, 29])
    slab("access", `access.bar.${x}`, x, -28, 2, 3, 12, 30, {
      r: 0.4,
      tone: "lo",
    });
  slab("access", "access.latch", 12, -29, 25, 5, 7, 5, { tone: "hi" });
  cylinder("access", "access.lock", 24, -26.5, 1.8, 47, 2, {
    inner: dot([24, -26.5, 49]),
  });
  slab("access", "access.threshold", 12, -14, 25, 18, 3, 0.8, {
    tone: "lo",
    inner: line(
      k.planOutline({ x: 16, y: -10, w: 17, d: 10, r: 0.7 }, 3.8, P),
      "faint",
    ),
  });

  // 5. An inspection head suspended over a supported evidence tray.
  slab("source", "source.base", 56, -40, 43, 54, 0, 3, { r: 2, tone: "lo" });
  slab("source", "source.post", 60, -36, 6, 8, 3, 57, {
    inner: line(
      k.sideSeam({ x: 60, y: -36, w: 6, d: 8, r: 1 }, 16, P, 5),
      "faint",
    ),
  });
  slab("source", "source.arm", 60, -36, 34, 8, 60, 5, {
    tone: "hi",
    inner: screws({ x: 60, y: -36, w: 34, d: 8 }, 65, 2),
  });
  slab("source", "source.head", 80, -36, 12, 8, 49, 11, {
    tone: "hi",
    seam: true,
  });
  cylinder("source", "source.lens", 86, -32, 2.5, 46, 3, { tone: "hi" });
  slab("source", "source.tray", 68, -23, 27, 30, 3, 4, {
    inner: screws({ x: 68, y: -23, w: 27, d: 30 }, 7, 2),
  });
  const evidence = { x: 73, y: -19, w: 17, d: 22 };
  slab(
    "source",
    "source.evidence",
    evidence.x,
    evidence.y,
    evidence.w,
    evidence.d,
    7,
    0.6,
    { tone: "hi", r: 0.3, inner: labels(evidence, 7.6) },
  );

  // 6. Three drawers: separate derived consumers over preserved evidence.
  slab("consumers", "archive.base", 109, -40, 46, 54, 0, 4, {
    r: 2,
    tone: "lo",
  });
  for (const x of [109, 151])
    slab("consumers", `archive.wall.${x}`, x, -40, 4, 54, 4, 54);
  slab("consumers", "archive.back", 113, -40, 38, 3, 4, 54);
  slab("consumers", "archive.roof", 109, -40, 46, 54, 58, 4, {
    tone: "hi",
    inner: screws({ x: 109, y: -40, w: 46, d: 54 }, 62),
  });
  for (const [i, z] of [4, 22, 40].entries()) {
    if (i)
      slab("consumers", `archive.shelf.${i}`, 113, -37, 38, 51, z - 2, 2, {
        tone: "lo",
        r: 0.3,
      });
    const drawer = { x: 114, y: -36, w: 36, d: 50, r: 0.8 };
    slab(
      "consumers",
      `archive.drawer.${i}`,
      drawer.x,
      drawer.y,
      drawer.w,
      drawer.d,
      z,
      15,
      {
        r: 0.8,
        tone: "hi",
        seam: true,
        inner: line(
          k.planOutline({ x: 119, y: -30, w: 26, d: 33, r: 1 }, z + 15, P),
          "faint",
        ),
      },
    );
    // Flush handle feet end on the actual front face at y=14.
    for (const x of [122, 140])
      slab(
        "consumers",
        `archive.handle-foot.${i}.${x}`,
        x,
        14,
        2,
        3,
        z + 6,
        3,
        { r: 0.3, tone: "lo" },
      );
    slab("consumers", `archive.handle.${i}`, 122, 17, 20, 2, z + 6, 3, {
      r: 0.5,
    });
  }

  // The slider's whole travel is checked in the same model as its live motion.
  const states = Array.from({ length: 21 }, (_, i) => ({
    label: `chapter travel ${i}/20`,
    shares: { carriage: i / 20 },
  }));
  A.settle(R, P, { states });
  R.items.sort((a, b) => a.key - b.key);
  A.auditOrExit(R, P, { frames: states, apart: false });
  if (process.argv.includes("--audit")) {
    // The browser translates parts without reordering the DOM. Verify that
    // fixed order directly, in addition to the kit's moving-key audit.
    const fixedOrder = R.items.map((item, index) => ({ ...item, key: index }));
    const overlap = A.overlapsOf(fixedOrder, P, { states });
    const rank = new Map(fixedOrder.map((item, index) => [item.name, index]));
    const domProblems = overlap.pairs.filter((pair) => {
      const aFirst =
        rank.get(fixedOrder[pair.a].name) < rank.get(fixedOrder[pair.b].name);
      return pair.front[aFirst ? 0 : 1].area >= overlap.least;
    });
    console.log(
      `fixed DOM order: ${domProblems.length} problems across ${states.length} travel poses`,
    );
    if (domProblems.length)
      throw new Error("The static painter order fails during carriage travel");
  }
  const markup = R.items
    .map((item) => {
      const motion = item.piece === "carriage" ? ' data-part="carriage"' : "";
      return `<g data-chapter="${item.piece}" data-shape="${item.name}"${motion}>${item.svg}</g>`;
    })
    .join("");
  return {
    count: R.items.length,
    vector: k.axisVector(P, [1, 0, 0]),
    svg: k.figureSvg({
      width,
      height,
      className: "workbench",
      label:
        "等距工单设备：卡片匣表示比赛身份，记录机表示持久意图，龙门表示 Sysbox 收敛，门闩表示 WireGuard 接入，读头表示 Tetragon 写入，抽屉表示只读消费。前方游标只表示讲解位置。",
      body: `<path class="iso-halo" d="${k.haloOf(base, -19, 14, P)}"/>${markup}`,
    }),
  };
}
