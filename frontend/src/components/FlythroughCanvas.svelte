<script lang="ts">
  import { onMount } from 'svelte';

  interface Props {
    theme: 'light' | 'dark';
    transitionKey: string;
  }

  let { theme, transitionKey }: Props = $props();

  let canvasEl: HTMLCanvasElement | undefined = $state();
  let warpVelocity = 0;
  let lastKey = '';

  $effect(() => {
    const key = transitionKey;
    if (lastKey && key !== lastKey) {
      // Trigger a crisp 3D flythrough surge when navigating between workflow steps
      warpVelocity = 26;
    }
    lastKey = key;
  });

  interface Card3D {
    x: number;
    y: number;
    z: number;
    w: number;
    h: number;
    rx: number;
    ry: number;
    rz: number;
    vrx: number;
    vry: number;
    vrz: number;
    accent: boolean;
  }

  onMount(() => {
    if (!canvasEl) return;
    const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    const ctx = canvasEl.getContext('2d');
    if (!ctx) return;

    let width = window.innerWidth;
    let height = window.innerHeight;
    let dpr = Math.min(window.devicePixelRatio || 1, 2);

    function resize() {
      if (!canvasEl) return;
      width = window.innerWidth;
      height = window.innerHeight;
      dpr = Math.min(window.devicePixelRatio || 1, 2);
      canvasEl.width = Math.floor(width * dpr);
      canvasEl.height = Math.floor(height * dpr);
      canvasEl.style.width = `${width}px`;
      canvasEl.style.height = `${height}px`;
      ctx!.setTransform(dpr, 0, 0, dpr, 0, 0);
    }
    resize();

    const cards: Card3D[] = Array.from({ length: 20 }, (_, i) => ({
      x: (Math.random() - 0.5) * 1500,
      y: (Math.random() - 0.5) * 1000,
      z: 120 + (i / 20) * 1300,
      w: 110 + Math.random() * 65,
      h: 145 + Math.random() * 80,
      rx: (Math.random() - 0.5) * 0.6,
      ry: (Math.random() - 0.5) * 0.7,
      rz: (Math.random() - 0.5) * 0.35,
      vrx: (Math.random() - 0.5) * 0.004,
      vry: (Math.random() - 0.5) * 0.005,
      vrz: (Math.random() - 0.5) * 0.003,
      accent: i % 4 === 0,
    }));

    let mouseX = 0;
    let mouseY = 0;
    let camYaw = 0;
    let camPitch = 0;

    function onMouseMove(e: MouseEvent) {
      mouseX = (e.clientX / Math.max(width, 1) - 0.5) * 2;
      mouseY = (e.clientY / Math.max(height, 1) - 0.5) * 2;
    }

    window.addEventListener('resize', resize);
    window.addEventListener('mousemove', onMouseMove, { passive: true });

    const focal = 460;
    let rafId = 0;

    function project(px: number, py: number, pz: number) {
      // Apply subtle camera tilt from cursor + flythrough banking
      const cosY = Math.cos(camYaw);
      const sinY = Math.sin(camYaw);
      const cosP = Math.cos(camPitch);
      const sinP = Math.sin(camPitch);

      const x1 = px * cosY - pz * sinY;
      const z1 = px * sinY + pz * cosY;
      const y2 = py * cosP - z1 * sinP;
      const z2 = py * sinP + z1 * cosP;

      const scale = focal / Math.max(z2, 30);
      return {
        x: width / 2 + x1 * scale,
        y: height / 2 + y2 * scale,
        scale,
        z: z2,
      };
    }

    function rotateLocal(lx: number, ly: number, rx: number, ry: number, rz: number) {
      // Rotate around Z, then X, then Y
      const cz = Math.cos(rz), sz = Math.sin(rz);
      const x1 = lx * cz - ly * sz;
      const y1 = lx * sz + ly * cz;

      const cx = Math.cos(rx), sx = Math.sin(rx);
      const y2 = y1 * cx;
      const z2 = y1 * sx;

      const cy = Math.cos(ry), sy = Math.sin(ry);
      const x3 = x1 * cy + z2 * sy;
      const z3 = -x1 * sy + z2 * cy;

      return { x: x3, y: y2, z: z3 };
    }

    function drawCard(c: Card3D, isDark: boolean) {
      const hw = c.w / 2;
      const hh = c.h / 2;
      const corners = [
        { x: -hw, y: -hh },
        { x: hw, y: -hh },
        { x: hw, y: hh },
        { x: -hw, y: hh },
      ].map((pt) => {
        const r = rotateLocal(pt.x, pt.y, c.rx, c.ry, c.rz);
        return project(c.x + r.x, c.y + r.y, c.z + r.z);
      });

      const avgZ = (corners[0].z + corners[1].z + corners[2].z + corners[3].z) / 4;
      if (avgZ <= 40 || avgZ > 1500) return;

      const depthAlpha = Math.max(0, Math.min(1, 1 - (avgZ - 140) / 1300)) *
        Math.min(1, (avgZ - 40) / 120);
      const baseAlpha = isDark ? 0.22 : 0.16;
      const alpha = depthAlpha * baseAlpha;
      if (alpha <= 0.006) return;

      const strokeColor = c.accent
        ? isDark
          ? `rgba(124, 107, 255, ${alpha * 1.45})`
          : `rgba(91, 70, 246, ${alpha * 1.35})`
        : isDark
          ? `rgba(161, 161, 184, ${alpha})`
          : `rgba(118, 118, 138, ${alpha})`;

      const fillColor = c.accent
        ? isDark
          ? `rgba(124, 107, 255, ${alpha * 0.18})`
          : `rgba(91, 70, 246, ${alpha * 0.13})`
        : isDark
          ? `rgba(16, 16, 24, ${alpha * 0.45})`
          : `rgba(255, 255, 255, ${alpha * 0.55})`;

      ctx!.beginPath();
      ctx!.moveTo(corners[0].x, corners[0].y);
      ctx!.lineTo(corners[1].x, corners[1].y);
      ctx!.lineTo(corners[2].x, corners[2].y);
      ctx!.lineTo(corners[3].x, corners[3].y);
      ctx!.closePath();
      ctx!.fillStyle = fillColor;
      ctx!.fill();
      ctx!.strokeStyle = strokeColor;
      ctx!.lineWidth = 1;
      ctx!.stroke();

      // Subtle wireframe "dossier lines" inside each floating 3D card
      const lineOffsets = [-0.26, -0.05, 0.12, 0.28];
      for (let li = 0; li < lineOffsets.length; li++) {
        const ly = c.h * lineOffsets[li];
        const lEnd = li === 0 ? hw * 0.45 : li === 3 ? hw * 0.25 : hw * 0.7;
        const p1r = rotateLocal(-hw * 0.72, ly, c.rx, c.ry, c.rz);
        const p2r = rotateLocal(lEnd, ly, c.rx, c.ry, c.rz);
        const s1 = project(c.x + p1r.x, c.y + p1r.y, c.z + p1r.z);
        const s2 = project(c.x + p2r.x, c.y + p2r.y, c.z + p2r.z);
        ctx!.beginPath();
        ctx!.moveTo(s1.x, s1.y);
        ctx!.lineTo(s2.x, s2.y);
        ctx!.strokeStyle = strokeColor;
        ctx!.lineWidth = li === 0 ? 1.5 : 0.85;
        ctx!.stroke();
      }
    }

    function frame() {
      ctx!.clearRect(0, 0, width, height);

      const isDark = theme === 'dark';
      const targetYaw = mouseX * 0.08;
      const targetPitch = -mouseY * 0.06 - warpVelocity * 0.0025;
      camYaw += (targetYaw - camYaw) * 0.06;
      camPitch += (targetPitch - camPitch) * 0.06;

      const speed = reduced ? 0 : 1.15 + warpVelocity;
      warpVelocity *= 0.91;
      if (warpVelocity < 0.05) warpVelocity = 0;

      for (const c of cards) {
        if (!reduced) {
          c.z -= speed;
          c.rx += c.vrx;
          c.ry += c.vry;
          c.rz += c.vrz;
          if (c.z < 55) {
            c.z = 1420;
            c.x = (Math.random() - 0.5) * 1500;
            c.y = (Math.random() - 0.5) * 1000;
          }
        }
      }

      // Painter's algorithm: sort farthest-to-nearest before drawing
      cards.sort((a, b) => b.z - a.z);
      for (const c of cards) {
        drawCard(c, isDark);
      }

      if (!reduced) {
        rafId = requestAnimationFrame(frame);
      }
    }

    frame();

    const mo = reduced
      ? new MutationObserver(() => {
          frame();
        })
      : null;
    if (mo) {
      mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
    }

    return () => {
      cancelAnimationFrame(rafId);
      mo?.disconnect();
      window.removeEventListener('resize', resize);
      window.removeEventListener('mousemove', onMouseMove);
    };
  });
</script>

<canvas bind:this={canvasEl} class="flythrough-canvas" aria-hidden="true"></canvas>

<style>
  .flythrough-canvas {
    position: fixed;
    inset: 0;
    z-index: 0;
    pointer-events: none;
  }
</style>
