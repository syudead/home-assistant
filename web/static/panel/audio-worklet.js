// マイクの音を画面に渡す部品と、返事の音を途切れないように鳴らす部品

registerProcessor("mic", class extends AudioWorkletProcessor {
  constructor() {
    super();
    this.size = Math.round(sampleRate / 50 / 128) * 128;
    this.reset();
  }
  reset() { this.block = new Float32Array(this.size); this.at = 0; }
  process([input]) {
    const x = input[0];
    if (!x) return true;
    this.block.set(x, this.at);
    this.at += x.length;
    if (this.at >= this.size) {
      this.port.postMessage(this.block, [this.block.buffer]);
      this.reset();
    }
    return true;
  }
});

registerProcessor("speaker", class extends AudioWorkletProcessor {
  constructor({ processorOptions: { cushion } }) {
    super();
    this.cushion = cushion * sampleRate; // これだけたまってから鳴らし始める
    this.clear();
    this.port.onmessage = ({ data }) => {
      if (!data) return this.clear();
      if (!this.left) this.waited = 0;
      this.queue.push(data);
      this.left += data.length;
    };
  }
  clear() { this.queue = []; this.at = this.left = this.waited = 0; this.playing = false; }
  process(_, [output]) {
    const out = output[0];
    if (!this.playing && this.left) {
      this.waited += out.length;
      this.playing = this.left >= this.cushion || this.waited > this.cushion * 2; // 短い音も鳴らす
    }
    for (let i = 0; this.playing && i < out.length;) {
      const part = this.queue[0];
      if (!part) { this.playing = false; break; }
      const n = Math.min(out.length - i, part.length - this.at);
      out.set(part.subarray(this.at, this.at + n), i);
      i += n; this.at += n; this.left -= n;
      if (this.at === part.length) { this.queue.shift(); this.at = 0; }
    }
    for (let c = 1; c < output.length; c++) output[c].set(out);
    return true;
  }
});
