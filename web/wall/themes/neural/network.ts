// Particle clusters, synapse bundles and the HUD ring adapted from agent-display NEURAL.
// https://github.com/cyberdaddyleo/agent-display, commit b2f6cec, MIT License.
// Copyright (c) 2026 cyberdaddy.
import {
  AdditiveBlending, BufferGeometry, Color, Float32BufferAttribute, Group, Line, LineBasicMaterial,
  LineLoop, LineSegments, PerspectiveCamera, Points, QuadraticBezierCurve3, Scene, ShaderMaterial, Vector2, Vector3,
  WebGLRenderer,
} from 'three'
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js'
import { EffectComposer } from 'three/examples/jsm/postprocessing/EffectComposer.js'
import { RenderPass } from 'three/examples/jsm/postprocessing/RenderPass.js'
import { ShaderPass } from 'three/examples/jsm/postprocessing/ShaderPass.js'
import { UnrealBloomPass } from 'three/examples/jsm/postprocessing/UnrealBloomPass.js'
import { FXAAShader } from 'three/examples/jsm/shaders/FXAAShader.js'
import type { FeedRow } from '../../data/adapt.ts'
import { FACT_KINDS, type SceneWorker } from '../../data/scene.ts'

const TAU = Math.PI * 2
const POINTS_PER_WORKER = 380
const VIEW_NAMES = ['正面', '斜视', '俯视', '侧视']
export { VIEW_NAMES }

const VERTEX = `
uniform float strength;
uniform float scale;
uniform float clock;
attribute float diameter;
varying float alpha;
void main() {
  vec4 p = modelViewMatrix * vec4(position, 1.0);
  gl_Position = projectionMatrix * p;
  gl_PointSize = clamp(diameter * scale / -p.z, 1.0, 24.0);
  alpha = strength * (0.86 + 0.14 * sin(clock * 2.5 + position.x * 24.0 + position.y * 12.0));
}
`
const FRAGMENT = `
uniform vec3 tint;
varying float alpha;
void main() {
  float d = length(gl_PointCoord - vec2(0.5)) * 2.0;
  float light = exp(-7.0 * d * d) * (1.0 - smoothstep(0.7, 1.0, d));
  gl_FragColor = vec4(tint, light * alpha);
}
`

function randomGenerator() {
  let seed = 0x5a4e7
  return () => {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0
    return seed / 4294967296
  }
}

function particles(center: Vector3, amount: number, radius: number, color: Color, random: () => number, branches: boolean) {
  const jitter = () => (random() + random() + random() - 1.5)
  const directions = Array.from({ length: 11 }, () => new Vector3(jitter(), jitter(), jitter()).normalize())
  const positions: number[] = []
  const sizes: number[] = []
  for (let i = 0; i < amount; i++) {
    const point = new Vector3(jitter() * radius, jitter() * radius, jitter() * radius)
    if (branches && i % 5 > 1) point.multiplyScalar(.36).addScaledVector(directions[i % directions.length], random() * radius * 1.65)
    point.add(center)
    positions.push(point.x, point.y, point.z)
    sizes.push(.012 + random() * .036)
  }
  const geometry = new BufferGeometry()
  geometry.setAttribute('position', new Float32BufferAttribute(positions, 3))
  geometry.setAttribute('diameter', new Float32BufferAttribute(sizes, 1))
  const material = new ShaderMaterial({
    uniforms: { tint: { value: color }, scale: { value: 860 }, strength: { value: .7 }, clock: { value: 0 } },
    vertexShader: VERTEX, fragmentShader: FRAGMENT, blending: AdditiveBlending,
    transparent: true, depthWrite: false,
  })
  return new Points(geometry, material)
}

function ring(radius: number, material: LineBasicMaterial, offset = 0, end = TAU) {
  const points = Array.from({ length: 160 }, (_, i) => {
    const angle = offset + end * i / 160
    return new Vector3(radius * Math.cos(angle), radius * Math.sin(angle), 0)
  })
  const geometry = new BufferGeometry().setFromPoints(points)
  return end === TAU ? new LineLoop(geometry, material) : new Line(geometry, material)
}

function curve(from: Vector3, to: Vector3, z = .25) {
  return new QuadraticBezierCurve3(from, from.clone().lerp(to, .5).add(new Vector3(0, 0, z)), to)
}

export function makeNetwork(canvas: HTMLCanvasElement) {
  const renderer = new WebGLRenderer({ canvas, antialias: false, alpha: false, powerPreference: 'high-performance' })
  const rootStyle = getComputedStyle(canvas)
  const cssColor = (name: string) => new Color(rootStyle.getPropertyValue(name).trim())
  const colors = rootStyle.getPropertyValue('--scene-palette').trim().split(/\s+/).map((value) => new Color(value))
  const bg = cssColor('--neural-bg')
  const accent = cssColor('--scene-accent')
  const done = cssColor('--scene-done')
  const stop = cssColor('--scene-stop')
  renderer.setClearColor(bg)
  const camera = new PerspectiveCamera(42, 1, .1, 70)
  camera.position.set(.1, -.7, 7.25)
  const controls = new OrbitControls(camera, canvas)
  controls.target.y = -.08
  controls.enablePan = false
  controls.minDistance = 3.4
  controls.maxDistance = 11
  controls.enableDamping = true
  const scene = new Scene()
  const world = new Group()
  scene.add(world)
  const centers = [new Vector3(), ...Array.from({ length: 12 }, (_, i) => {
    const spin = Math.PI / 2 - (i + 1) * TAU / 13
    return new Vector3(1.1 * Math.cos(spin), 1.1 * Math.sin(spin), i % 2 ? .18 : -.18)
  })]
  const endpoints = FACT_KINDS.map((_, index) => {
    const angle = Math.PI / 2 - index * TAU / FACT_KINDS.length
    return new Vector3(Math.cos(angle) * 2.02, Math.sin(angle) * 2.02, 0)
  })
  const random = randomGenerator()
  const clouds = centers.map((point, i) => particles(point, i ? POINTS_PER_WORKER : 660, i ? .29 : .54, colors[i % colors.length], random, true))
  const dust = particles(new Vector3(), 3200, 3.2, accent, random, false)
  const dim = new LineBasicMaterial({ color: accent, transparent: true, opacity: .18, depthWrite: false })
  const fine = new LineBasicMaterial({ color: accent, transparent: true, opacity: .085, depthWrite: false })
  const veins = clouds.map((cloud, index) => {
    const positions = cloud.geometry.getAttribute('position')
    const segments: number[] = []
    const a = new Vector3(), b = new Vector3(), other = new Vector3()
    for (let i = 0; i < positions.count; i++) {
      a.fromBufferAttribute(positions, i)
      let distance = Infinity
      for (let j = 0; j < 18; j++) {
        const candidate = (i + 1 + Math.floor(random() * (positions.count - 1))) % positions.count
        other.fromBufferAttribute(positions, candidate)
        const d = a.distanceToSquared(other)
        if (d < distance) { distance = d; b.copy(other) }
      }
      if (distance < .08) segments.push(a.x, a.y, a.z, b.x, b.y, b.z)
    }
    const geometry = new BufferGeometry()
    geometry.setAttribute('position', new Float32BufferAttribute(segments, 3))
    return new LineSegments(geometry, new LineBasicMaterial({
      color: colors[index % colors.length], transparent: true, opacity: index === 0 ? .48 : .32,
      depthWrite: false, blending: AdditiveBlending,
    }))
  })
  const ticks: number[] = []
  for (let i = 0; i < 260; i++) {
    const th = i / 260 * TAU
    const start = i % 5 ? 1.97 : 1.93
    ticks.push(start * Math.cos(th), start * Math.sin(th), 0, 2.043 * Math.cos(th), 2.043 * Math.sin(th), 0)
  }
  const dial = new BufferGeometry()
  dial.setAttribute('position', new Float32BufferAttribute(ticks, 3))
  world.add(...veins, new LineSegments(dial, new LineBasicMaterial({color: accent, opacity: .45, transparent: true})))
  world.add(dust, ...clouds, ring(1.75, dim), ring(1.81, fine), ring(1.96, fine), ring(2.05, dim), ring(2.12, dim), ring(2.22, fine))
  for (let i = 0; i < centers.length - 1; i++) {
    const position = centers[i + 1]
    const neighbor = centers[(i + 1) % (centers.length - 1) + 1]
    const angle = Math.atan2(position.y, position.x)
    world.add(ring(2.09, dim, angle - .15, .3))
    for (let j = 0; j < 6; j++) {
      const jitter = new Vector3((random() - .5) * .25, (random() - .5) * .25, (random() - .5) * .34)
      const from = position.clone().add(jitter)
      const next = neighbor.clone().sub(jitter)
      world.add(new Line(new BufferGeometry().setFromPoints(curve(centers[0], from, jitter.z).getPoints(20)), fine))
      world.add(new Line(new BufferGeometry().setFromPoints(curve(from, next, -.28 + jitter.z).getPoints(20)), dim))
    }
  }
  for (const [i, point] of endpoints.entries()) world.add(particles(point, 20, .045, colors[i], random, false))

  const composer = new EffectComposer(renderer)
  const bloom = new UnrealBloomPass(new Vector2(1, 1), 1.38, .58, .07)
  const fxaa = new ShaderPass(FXAAShader)
  composer.addPass(new RenderPass(scene, camera))
  composer.addPass(bloom)
  composer.addPass(fxaa)

  const signals: { length: number; path: QuadraticBezierCurve3; head: Points<BufferGeometry, ShaderMaterial>; tail: Line<BufferGeometry, LineBasicMaterial> }[] = []
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches
  let elapsed = 0
  let density = 1
  let timing = 0
  let frameCount = 0
  let focus: number | null = null
  const projection = new Vector3()
  const cameraGoal = new Vector3()
  const targetGoal = new Vector3()
  let reframe = false
  controls.addEventListener('start', () => { reframe = false })

  function resize() {
    const width = canvas.clientWidth, height = canvas.clientHeight
    if (!width || !height) return
    const bounds = canvas.getBoundingClientRect()
    const pixelRatio = Math.min(window.devicePixelRatio || 1, 1.75) * density * Math.min(1, bounds.width / width)
    renderer.setPixelRatio(pixelRatio)
    renderer.setSize(width, height, false)
    composer.setPixelRatio(pixelRatio)
    composer.setSize(width, height)
    fxaa.material.uniforms.resolution.value.set(1 / (width * pixelRatio), 1 / (height * pixelRatio))
    camera.aspect = width / height
    camera.updateProjectionMatrix()
  }

  function pulse(event: FeedRow, slots: readonly (SceneWorker | null)[]) {
    if (reduce) return
    const slot = slots.findIndex((worker) => worker?.worker.intent_id === event.intentID)
    const kind = FACT_KINDS.findIndex((entry) => entry === event.factKind)
    const start = centers[slot + 1]
    if (event.verb === '落账' ? kind < 0 : slot < 0) return
    const from = event.verb === '派发' ? centers[0] : start
    const to = event.verb === '落账' ? endpoints[kind] : event.verb === '派发' ? start : centers[0]
    const tint = event.verb === '停止' ? stop : event.verb === '完成' ? done : event.verb === '落账' ? colors[kind] : accent
    const path = curve(from, to, .38)
    const head = particles(new Vector3(), 8, .048, tint, random, false)
    head.material.uniforms.strength.value = 1.6
    const tail = new Line(new BufferGeometry().setFromPoints(path.getPoints(30)),
      new LineBasicMaterial({ color: tint, transparent: true, opacity: 0, depthWrite: false, blending: AdditiveBlending }))
    head.position.copy(from)
    world.add(head, tail)
    signals.push({ length: 0, path, head, tail })
  }

  function remove(signal: typeof signals[number]) {
    signal.head.removeFromParent()
    signal.tail.removeFromParent()
    signal.head.geometry.dispose()
    signal.head.material.dispose()
    signal.tail.geometry.dispose()
    signal.tail.material.dispose()
  }

  function frame(dt: number, slots: readonly (SceneWorker | null)[], labels: readonly (HTMLElement | null)[]) {
    elapsed += reduce ? 0 : dt
    if (reframe) {
      const factor = reduce ? 1 : Math.min(1, dt * 5)
      camera.position.lerp(cameraGoal, factor)
      controls.target.lerp(targetGoal, factor)
      reframe = camera.position.distanceToSquared(cameraGoal) > .0001
    }
    controls.update()
    if (!reduce) world.rotation.y = .13 * Math.sin(elapsed * .22)
    for (const [i, cloud] of clouds.entries()) {
      const slot = slots[i - 1]
      const uniform = cloud.material.uniforms
      uniform.clock.value = elapsed
      const emphasis = focus !== null && focus !== i ? .36 : 1
      uniform.strength.value = emphasis * (i === 0 ? 1.85 : slot?.worker.running ? 1.62 : slot ? 1.05 : .31)
      uniform.tint.value.copy(slot?.state === 'stopped' ? stop : colors[i % colors.length])
      veins[i].material.color.copy(uniform.tint.value)
      veins[i].material.opacity = emphasis * (i === 0 ? .49 : slot?.worker.running ? .43 : slot ? .28 : .08)
    }
    for (let i = signals.length - 1; i >= 0; i--) {
      const signal = signals[i]
      signal.length += dt
      if (signal.length >= 1.45) {
        remove(signal)
        signals.splice(i, 1)
      } else {
        signal.head.position.copy(signal.path.getPoint(Math.min(1, signal.length)))
        signal.tail.material.opacity = .7 * Math.sin(Math.PI * signal.length / 1.45)
        signal.tail.geometry.setDrawRange(0, Math.ceil(31 * Math.min(1, signal.length)))
      }
    }
    composer.render()
    for (const [i, label] of labels.entries()) {
      if (!label) continue
      const azimuth = Math.PI / 2 - i * TAU / 13
      projection.set(2.19 * Math.cos(azimuth), 2.19 * Math.sin(azimuth), 0)
      world.localToWorld(projection)
      projection.project(camera)
      label.style.left = `${(projection.x + 1) * 50}%`
      label.style.top = `${(1 - projection.y) * 50}%`
    }
    timing += dt
    frameCount++
    if (timing >= 3) {
      if (frameCount / timing < 28 && density > .55) {
        density = Math.max(.55, density - .2)
        for (const cloud of clouds) cloud.geometry.setDrawRange(0, Math.floor(cloud.geometry.getAttribute('position').count * density))
        dust.geometry.setDrawRange(0, Math.floor(3200 * density))
        resize()
      }
      timing = 0
      frameCount = 0
    }
  }

  return {
    resize, frame, pulse,
    view(index: number) {
      const views = [[.1, -.7, 7.25], [2.7, -2.9, 6], [0, .05, 7.25], [-4.5, 1.8, 5.1]]
      cameraGoal.fromArray(views[index])
      targetGoal.set(0, -.08, 0)
      reframe = true
    },
    focus(index: number | null) {
      focus = index
      targetGoal.copy(index === null ? centers[0] : centers[index])
      cameraGoal.copy(targetGoal).add(new Vector3(.1, -.8, index === null ? 7.25 : 5.1))
      reframe = true
    },
    dispose() {
      controls.dispose()
      signals.forEach(remove)
      const materials = new Set<LineBasicMaterial | ShaderMaterial>()
      world.traverse((object) => {
        if (object instanceof Line || object instanceof Points) {
          object.geometry.dispose()
          materials.add(object.material as LineBasicMaterial | ShaderMaterial)
        }
      })
      materials.forEach((material) => material.dispose())
      bloom.dispose()
      fxaa.dispose()
      composer.dispose()
      renderer.dispose()
    },
  }
}
