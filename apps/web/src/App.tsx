import { useCallback, useEffect, useRef, useState } from 'react';
import type { PointerEvent as ReactPointerEvent } from 'react';
import {
  Check,
  Eraser,
  LoaderCircle,
  RotateCcw,
  Sparkles,
  Undo2,
} from 'lucide-react';
import './App.css';

type Stroke = {
  x: number[];
  y: number[];
  t: number[];
};

type Candidate = {
  text: string;
  score: number;
};

type CurveSource = {
  stroke_index: number | null;
  pen_up: boolean;
  bridge_from?: number;
  bridge_to?: number;
};

type FrameToken = {
  top_char: string;
  top_prob: number;
  blank_prob: number;
  is_blank: boolean;
};

type Alignment = {
  char: string;
  start_frame: number;
  end_frame: number;
  peak_frame: number;
  source: CurveSource;
};

type Group = {
  char: string;
  stroke_indices: number[];
  bbox: [number, number, number, number];
};

type SegmentationResult = {
  language: string;
  text: string;
  score: number;
  candidates: Candidate[];
  has_lm: boolean;
  num_frames: number;
  elapsed_ms: number;
  alignment_warning?: string;
  grouping_warning?: string;
  frame_sources: CurveSource[];
  frame_tokens: FrameToken[];
  alignments: Alignment[];
  groups_hybrid: Group[];
  groups_midpoint: Group[];
};

type ApiEnvelope<T> = {
  ok: boolean;
  data?: T;
  error?: { code: string; message: string };
};

type Weights = {
  gap_weight: number;
  overlap_penalty: number;
  anchor_penalty: number;
  internal_gap_penalty: number;
};

const PALETTE = [
  '#2563eb',
  '#dc2626',
  '#059669',
  '#d97706',
  '#7c3aed',
  '#0891b2',
  '#be123c',
  '#4d7c0f',
];

const DEFAULT_WEIGHTS: Weights = {
  gap_weight: 2,
  overlap_penalty: 4,
  anchor_penalty: 1.5,
  internal_gap_penalty: 0.8,
};

const WEIGHT_CONTROLS: {
  key: keyof Weights;
  label: string;
  min: number;
  max: number;
  step: number;
}[] = [
  { key: 'gap_weight', label: '组间间隙奖励', min: 0, max: 5, step: 0.1 },
  { key: 'overlap_penalty', label: '组间重叠惩罚', min: 0, max: 10, step: 0.2 },
  { key: 'anchor_penalty', label: 'CTC 锚点惩罚', min: 0, max: 5, step: 0.1 },
  { key: 'internal_gap_penalty', label: '组内空隙惩罚', min: 0, max: 4, step: 0.1 },
];

const EMPTY_TIMELINE_HINT = '识别后会显示每个曲线帧的 top-1 token、来源笔画和对齐尖峰。';

function getGroups(result: SegmentationResult | null, mode: 'hybrid' | 'midpoint') {
  if (!result) return [];
  return mode === 'hybrid' ? result.groups_hybrid : result.groups_midpoint;
}

function formatSource(source?: CurveSource) {
  if (!source) return '';
  if (source.pen_up) return `up${source.bridge_from}→${source.bridge_to}`;
  return `s${source.stroke_index ?? '—'}`;
}

function errorMessage(payload: ApiEnvelope<unknown> | null, fallback: string) {
  return payload?.error?.message || fallback;
}

function App() {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const strokesRef = useRef<Stroke[]>([]);
  const activeStrokeRef = useRef<Stroke | null>(null);
  const pointerIdRef = useRef<number | null>(null);
  const requestIdRef = useRef(0);
  const regroupTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const resizeObserverRef = useRef<ResizeObserver | null>(null);
  const [strokes, setStrokes] = useState<Stroke[]>([]);
  const [languages, setLanguages] = useState<string[]>([]);
  const [language, setLanguage] = useState('');
  const [useLm, setUseLm] = useState(false);
  const [weights, setWeights] = useState(DEFAULT_WEIGHTS);
  const [result, setResult] = useState<SegmentationResult | null>(null);
  const [displayMode, setDisplayMode] = useState<'hybrid' | 'midpoint'>('hybrid');
  const [status, setStatus] = useState('正在连接本地 Zimo API…');
  const [statusIsError, setStatusIsError] = useState(false);
  const [isRunning, setIsRunning] = useState(false);
  const [showApiDocs, setShowApiDocs] = useState(false);

  const updateStrokes = useCallback((nextStrokes: Stroke[]) => {
    strokesRef.current = nextStrokes;
    setStrokes(nextStrokes);
  }, []);

  const clearResults = useCallback(() => {
    requestIdRef.current += 1;
    setResult(null);
    setIsRunning(false);
  }, []);

  const drawCanvas = useCallback(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const context = canvas.getContext('2d');
    if (!context) return;

    const bounds = canvas.getBoundingClientRect();
    const ratio = window.devicePixelRatio || 1;
    const width = Math.max(1, Math.round(bounds.width * ratio));
    const height = Math.max(1, Math.round(bounds.height * ratio));
    if (canvas.width !== width || canvas.height !== height) {
      canvas.width = width;
      canvas.height = height;
    }

    context.setTransform(ratio, 0, 0, ratio, 0, 0);
    context.clearRect(0, 0, bounds.width, bounds.height);
    const allStrokes = strokesRef.current;
    const groups = getGroups(result, displayMode);

    groups.forEach((group, groupIndex) => {
      const color = PALETTE[groupIndex % PALETTE.length];
      const [x0, y0, x1, y1] = group.bbox;
      context.save();
      context.strokeStyle = color;
      context.lineWidth = 1.5;
      context.setLineDash([5, 4]);
      context.strokeRect(x0 - 6, y0 - 6, x1 - x0 + 12, y1 - y0 + 12);
      context.setLineDash([]);
      context.fillStyle = color;
      context.font = "bold 16px -apple-system, 'PingFang SC', sans-serif";
      context.textAlign = 'center';
      context.textBaseline = 'bottom';
      context.fillText(group.char, (x0 + x1) / 2, Math.max(18, y0 - 10));
      context.restore();
    });

    allStrokes.forEach((stroke, strokeIndex) => {
      if (!stroke.x.length) return;
      const groupIndex = groups.findIndex((group) => group.stroke_indices.includes(strokeIndex));
      context.beginPath();
      context.moveTo(stroke.x[0], stroke.y[0]);
      for (let pointIndex = 1; pointIndex < stroke.x.length; pointIndex += 1) {
        context.lineTo(stroke.x[pointIndex], stroke.y[pointIndex]);
      }
      context.strokeStyle =
        groupIndex >= 0 ? PALETTE[groupIndex % PALETTE.length] : '#1b2230';
      context.lineWidth = 3.2;
      context.lineCap = 'round';
      context.lineJoin = 'round';
      context.stroke();
    });
  }, [displayMode, result]);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    resizeObserverRef.current = new ResizeObserver(drawCanvas);
    resizeObserverRef.current.observe(canvas);
    drawCanvas();
    return () => resizeObserverRef.current?.disconnect();
  }, [drawCanvas]);

  useEffect(() => {
    let active = true;
    fetch('/api/v1/languages')
      .then(async (response) => {
        const payload = (await response.json()) as ApiEnvelope<{ languages: string[] }>;
        if (!response.ok || !payload.ok || !payload.data) {
          throw new Error(errorMessage(payload, '无法获取可用语言'));
        }
        if (!active) return;
        const availableLanguages = payload.data.languages;
        setLanguages(availableLanguages);
        const initialLanguage = availableLanguages.includes('zh-Hani')
          ? 'zh-Hani'
          : availableLanguages[0] || '';
        setLanguage(initialLanguage);
        setStatus(
          availableLanguages.length
            ? `本地服务已连接 · ${availableLanguages.join('、')}`
            : '本地服务已连接，但没有可用语言模型',
        );
        setStatusIsError(availableLanguages.length === 0);
      })
      .catch((error: unknown) => {
        if (!active) return;
        setStatus(
          `连接本地服务失败：${error instanceof Error ? error.message : String(error)}`,
        );
        setStatusIsError(true);
      });

    return () => {
      active = false;
    };
  }, []);

  useEffect(
    () => () => {
      if (regroupTimerRef.current) clearTimeout(regroupTimerRef.current);
    },
    [],
  );

  const runSegment = useCallback(
    async (targetOverride?: string, weightsOverride = weights) => {
      if (!strokesRef.current.length) {
        setStatus('请先在画布上写字。');
        setStatusIsError(true);
        return;
      }

      const activeRequestId = ++requestIdRef.current;
      setIsRunning(true);
      setStatus(`正在调用本地服务识别与切分 (${language})…`);
      setStatusIsError(false);
      try {
        const response = await fetch('/api/v1/segmentations', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            language,
            use_lm: useLm,
            nbest: 5,
            strokes: strokesRef.current,
            target: targetOverride,
            weights: weightsOverride,
          }),
        });
        const payload = (await response.json().catch(() => null)) as
          | ApiEnvelope<{
              language: string;
              recognition: {
                text: string;
                score: number;
                candidates: Candidate[];
                has_lm: boolean;
              };
              segmentation: Omit<
                SegmentationResult,
                'language' | 'text' | 'score' | 'candidates' | 'has_lm' | 'elapsed_ms'
              >;
              elapsed_ms: number;
            }>
          | null;
        if (activeRequestId !== requestIdRef.current) return;
        if (!response.ok || !payload?.ok || !payload.data) {
          throw new Error(errorMessage(payload, '未知错误'));
        }

        const data = payload.data;
        setResult({
          ...data.segmentation,
          language: data.language,
          text: data.recognition.text || '',
          score: data.recognition.score,
          candidates: data.recognition.candidates || [],
          has_lm: data.recognition.has_lm,
          elapsed_ms: data.elapsed_ms,
        });
        setStatus(
          `识别完成：「${data.recognition.text || '(空)'}」 · ${data.elapsed_ms.toFixed(0)} ms`,
        );
        setStatusIsError(false);
      } catch (error) {
        if (activeRequestId !== requestIdRef.current) return;
        setStatus(`请求失败：${error instanceof Error ? error.message : String(error)}`);
        setStatusIsError(true);
      } finally {
        if (activeRequestId === requestIdRef.current) setIsRunning(false);
      }
    },
    [language, useLm, weights],
  );

  const updateWeight = (key: keyof Weights, value: number) => {
    const nextWeights = { ...weights, [key]: value };
    setWeights(nextWeights);
    if (!result) return;
    if (regroupTimerRef.current) clearTimeout(regroupTimerRef.current);
    regroupTimerRef.current = setTimeout(() => {
      void runSegment(result.text, nextWeights);
    }, 350);
  };

  const resetWeights = () => {
    if (regroupTimerRef.current) clearTimeout(regroupTimerRef.current);
    setWeights(DEFAULT_WEIGHTS);
    if (result && strokesRef.current.length) {
      regroupTimerRef.current = setTimeout(() => {
        void runSegment(result.text, DEFAULT_WEIGHTS);
      }, 0);
    }
  };

  const pointFromEvent = (event: ReactPointerEvent<HTMLCanvasElement>) => {
    const bounds = event.currentTarget.getBoundingClientRect();
    return {
      x: event.clientX - bounds.left,
      y: event.clientY - bounds.top,
      t: Math.round(event.timeStamp),
    };
  };

  const startStroke = (event: ReactPointerEvent<HTMLCanvasElement>) => {
    if (event.button !== 0 && event.pointerType === 'mouse') return;
    if (result) clearResults();
    event.currentTarget.setPointerCapture(event.pointerId);
    pointerIdRef.current = event.pointerId;
    const point = pointFromEvent(event);
    const stroke = { x: [point.x], y: [point.y], t: [point.t] };
    activeStrokeRef.current = stroke;
    updateStrokes([...strokesRef.current, stroke]);
    drawCanvas();
  };

  const continueStroke = (event: ReactPointerEvent<HTMLCanvasElement>) => {
    const stroke = activeStrokeRef.current;
    if (!stroke || pointerIdRef.current !== event.pointerId) return;
    const point = pointFromEvent(event);
    const lastIndex = stroke.x.length - 1;
    if (Math.hypot(point.x - stroke.x[lastIndex], point.y - stroke.y[lastIndex]) < 0.8) {
      return;
    }
    stroke.x.push(point.x);
    stroke.y.push(point.y);
    stroke.t.push(Math.max(stroke.t[lastIndex] + 1, point.t));
    updateStrokes([...strokesRef.current]);
    drawCanvas();
  };

  const finishStroke = (event: ReactPointerEvent<HTMLCanvasElement>) => {
    if (pointerIdRef.current !== event.pointerId) return;
    pointerIdRef.current = null;
    activeStrokeRef.current = null;
  };

  const undoStroke = () => {
    if (!strokesRef.current.length) return;
    updateStrokes(strokesRef.current.slice(0, -1));
    clearResults();
  };

  const clearCanvas = () => {
    updateStrokes([]);
    clearResults();
    setStatus('画布已清空。');
    setStatusIsError(false);
  };

  const groups = getGroups(result, displayMode);
  const peakByFrame = new Map(
    (result?.alignments || []).map((alignment, index) => [
      alignment.peak_frame,
      { char: alignment.char, color: PALETTE[index % PALETTE.length] },
    ]),
  );

  if (showApiDocs) {
    return (
      <main className="app-shell docs-shell">
        <header className="page-header docs-header">
          <div>
            <p className="eyebrow">ZIMO · API</p>
            <h1>API 文档</h1>
          </div>
          <button className="button button-quiet" onClick={() => setShowApiDocs(false)}>
            返回书写台
          </button>
        </header>
        <p className="page-intro">HTTP JSON 接口 · 默认地址：当前站点的 `/api/v1`</p>

        <section className="card docs-card">
          <div className="section-heading">
            <div><p className="eyebrow">GET</p><h2>服务信息</h2></div>
            <code>/api/v1</code>
          </div>
          <p>返回服务名称、版本和端点列表。</p>
          <pre>{`curl ${window.location.origin}/api/v1`}</pre>
        </section>

        <section className="card docs-card">
          <div className="section-heading">
            <div><p className="eyebrow">GET</p><h2>健康检查</h2></div>
            <code>/api/v1/health</code>
          </div>
          <p>检查 API 进程是否可响应。</p>
          <pre>{`curl ${window.location.origin}/api/v1/health`}</pre>
        </section>

        <section className="card docs-card">
          <div className="section-heading">
            <div><p className="eyebrow">GET</p><h2>可用语言</h2></div>
            <code>/api/v1/languages</code>
          </div>
          <p>返回已安装并可用的语言模型。</p>
          <pre>{`curl ${window.location.origin}/api/v1/languages`}</pre>
        </section>

        <section className="card docs-card">
          <div className="section-heading">
            <div><p className="eyebrow">POST · application/json</p><h2>手写识别</h2></div>
            <code>/api/v1/recognitions</code>
          </div>
          <p>请求字段：`language` 为语言标签，`strokes` 为笔画数组，`use_lm` 控制语言模型，`nbest` 为候选数量。</p>
          <pre>{`curl -X POST ${window.location.origin}/api/v1/recognitions \\
  -H 'Content-Type: application/json' \\
  -d '{"language":"zh-Hani","use_lm":false,"nbest":5,"strokes":[{"x":[40,80,120],"y":[60,40,70],"t":[0,80,160]}]}'`}</pre>
        </section>

        <section className="card docs-card">
          <div className="section-heading">
            <div><p className="eyebrow">POST · application/json</p><h2>识别与切分</h2></div>
            <code>/api/v1/segmentations</code>
          </div>
          <p>请求字段与识别接口相同，可选 `target` 指定对齐文本，`weights` 调整分组权重。响应包含识别候选、CTC 帧对齐和两种整笔分组结果。</p>
          <pre>{`curl -X POST ${window.location.origin}/api/v1/segmentations \\
  -H 'Content-Type: application/json' \\
  -d '{"language":"zh-Hani","use_lm":false,"nbest":5,"target":"明","strokes":[{"x":[40,80,120],"y":[60,40,70],"t":[0,80,160]}]}'`}</pre>
        </section>

        <section className="card docs-card">
          <div className="section-heading"><h2>通用说明</h2></div>
          <ul>
            <li>成功响应格式为 `{`{"ok":true,"data":{}}`}`。</li>
            <li>失败响应提供 `{`{"ok":false,"error":{"code":"...","message":"..."}}`}`。</li>
            <li>坐标和时间使用数组；每个 stroke 包含等长的 `x`、`y` 和可选 `t`。</li>
          </ul>
        </section>
      </main>
    );
  }

  return (
    <main className="app-shell">
      <header className="page-header">
        <div>
          <p className="eyebrow">ZIMO</p>
          <h1>手写识别与切分</h1>
        </div>
        <div className="connection-pill">
          <span className={`connection-dot${statusIsError ? ' offline' : ''}`} />
          {statusIsError ? '未连接' : '服务就绪'}
        </div>
        <button className="docs-link" onClick={() => setShowApiDocs(true)}>API 文档</button>
      </header>

      <p className="page-intro">支持连续书写，也可以分笔叠写同一个字。</p>

      <section className="card writing-card">
        <div className="toolbar">
          <label className="select-field">
            <span>识别语言</span>
            <select
              value={language}
              onChange={(event) => {
                setLanguage(event.target.value);
                clearResults();
              }}
              disabled={!languages.length}
            >
              {languages.map((item) => (
                <option key={item} value={item}>
                  {item === 'zh-Hani' ? '中文' : item === 'en-US' ? '英文' : item} ({item})
                </option>
              ))}
            </select>
          </label>
          <label className="lm-toggle">
            <input
              type="checkbox"
              checked={useLm}
              onChange={(event) => setUseLm(event.target.checked)}
            />
            <span className="toggle-track" />
            <span>语言模型</span>
          </label>
          <div className="toolbar-spacer" />
          <button className="button button-quiet" onClick={undoStroke} disabled={!strokes.length}>
            <Undo2 size={15} />
            撤销
          </button>
          <button className="button button-quiet" onClick={clearCanvas} disabled={!strokes.length}>
            <Eraser size={15} />
            清空
          </button>
          <button
            className="button button-primary"
            onClick={() => void runSegment()}
            disabled={isRunning || !language}
          >
            {isRunning ? <LoaderCircle className="spin" size={16} /> : <Sparkles size={15} />}
            {isRunning ? '识别中' : '识别并切分'}
          </button>
        </div>

        <div className="canvas-frame">
          <canvas
            ref={canvasRef}
            aria-label="手写输入画布"
            onPointerDown={startStroke}
            onPointerMove={continueStroke}
            onPointerUp={finishStroke}
            onPointerCancel={finishStroke}
          />
          {!strokes.length && (
            <div className="canvas-placeholder">
              <span className="placeholder-icon">
                字
              </span>
              <span>在这里书写</span>
            </div>
          )}
        </div>
        <div className="status-bar">
          <span className={statusIsError ? 'status-error' : ''}>
            <span className={`status-dot${statusIsError ? ' offline' : ''}`} />
            {status}
          </span>
          <span className="stroke-count">
            {strokes.length} 笔 <i /> {strokes.reduce((total, stroke) => total + stroke.x.length, 0)} 点
          </span>
        </div>
      </section>

      <div className="results-grid">
        <section className="card result-card">
          <div className="section-heading">
            <div>
              <p className="eyebrow">RECOGNITION</p>
              <h2>识别结果</h2>
            </div>
            <div className="segmentation-switch">
              <button
                className={displayMode === 'hybrid' ? 'selected' : ''}
                onClick={() => setDisplayMode('hybrid')}
              >
                Hybrid DP
              </button>
              <button
                className={displayMode === 'midpoint' ? 'selected' : ''}
                onClick={() => setDisplayMode('midpoint')}
              >
                CTC 中点
              </button>
            </div>
          </div>

          <div className="recognized-text">{result?.text || '—'}</div>
          {result?.candidates.length ? (
            <div className="candidate-list">
              {result.candidates.map((candidate, index) => (
                <button
                  className={`candidate-chip${candidate.text === result.text ? ' active' : ''}`}
                  key={`${candidate.text}-${index}`}
                  onClick={() => void runSegment(candidate.text)}
                  title="点击使用该候选重新切分"
                >
                  {candidate.text || '(空)'}
                  <span>{candidate.score.toFixed(2)}</span>
                </button>
              ))}
            </div>
          ) : null}

          {result?.alignment_warning || result?.grouping_warning ? (
            <div className="warning-note">
              {[result.alignment_warning, result.grouping_warning].filter(Boolean).join(' ')}
            </div>
          ) : null}

          {groups.length ? (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>字符</th>
                    <th>笔画</th>
                    <th>CTC 尖峰</th>
                    <th>边界框</th>
                  </tr>
                </thead>
                <tbody>
                  {groups.map((group, index) => {
                    const alignment = result?.alignments.find(
                      (item) => item.char === group.char,
                    );
                    return (
                      <tr key={`${group.char}-${index}`}>
                        <td>
                          <span
                            className="character-swatch"
                            style={{ backgroundColor: PALETTE[index % PALETTE.length] }}
                          />
                          <strong>{group.char}</strong>
                        </td>
                        <td>{group.stroke_indices.join(', ')}</td>
                        <td>
                          {alignment
                            ? `#${alignment.peak_frame} · ${formatSource(alignment.source)}`
                            : '—'}
                        </td>
                        <td>
                          {Math.round(group.bbox[2] - group.bbox[0])} ×{' '}
                          {Math.round(group.bbox[3] - group.bbox[1])}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          ) : (
            <div className="empty-state">
              <span>{result ? '无法完成整笔画切分，请查看提示。' : '识别后将在这里显示字符分组。'}</span>
            </div>
          )}
        </section>

        <section className="card weights-card">
          <div className="section-heading">
            <div>
              <p className="eyebrow">SEGMENTATION</p>
              <h2>切分参数</h2>
            </div>
            <button className="reset-button" onClick={resetWeights} title="恢复默认参数">
              <RotateCcw size={14} />
              重置
            </button>
          </div>
          <div className="weight-controls">
            {WEIGHT_CONTROLS.map((control) => (
              <label className="weight-control" key={control.key}>
                <span className="weight-label">{control.label}</span>
                <input
                  type="range"
                  min={control.min}
                  max={control.max}
                  step={control.step}
                  value={weights[control.key]}
                  onChange={(event) => updateWeight(control.key, Number(event.target.value))}
                />
                <span className="weight-value">{weights[control.key].toFixed(1)}</span>
              </label>
            ))}
          </div>
          <div className="weight-tip">
            <Check size={15} />
            <span>
              调整权重后会带着当前笔画重新请求本地分割服务。可尝试“明”“林”等左右结构。
            </span>
          </div>
        </section>
      </div>

      <section className="card timeline-card">
        <div className="section-heading timeline-heading">
          <div>
            <p className="eyebrow">CTC ALIGNMENT</p>
            <h2>曲线帧时间线</h2>
          </div>
          {result ? (
            <span className="frame-summary">
              {result.num_frames} 帧 <i /> {result.elapsed_ms.toFixed(0)} ms
            </span>
          ) : null}
        </div>
        {result?.frame_tokens.length ? (
          <div className="timeline">
            {result.frame_tokens.map((token, index) => {
              const peak = peakByFrame.get(index);
              return (
                <div
                  className={`timeline-frame${token.is_blank ? ' blank' : ''}${peak ? ' peak' : ''}`}
                  key={index}
                  style={
                    peak
                      ? { borderColor: peak.color, color: peak.color }
                      : undefined
                  }
                  title={`frame ${index} | top=${token.top_char} (${(token.top_prob * 100).toFixed(1)}%) | blank=${(token.blank_prob * 100).toFixed(1)}%`}
                >
                  <span className="frame-token">{peak?.char || token.top_char}</span>
                  <span className="frame-source">
                    {index}: {formatSource(result.frame_sources[index])}
                  </span>
                </div>
              );
            })}
          </div>
        ) : (
          <div className="timeline-empty">{EMPTY_TIMELINE_HINT}</div>
        )}
      </section>

      <footer className="page-footer">
        <span>ZIMO INK LAB</span>
        <span>本地运行 · 笔迹仅发送至本地 API</span>
      </footer>
    </main>
  );
}

export default App;
