"""1回呼んだら、1つの用件で通話を終える。

watcher/one_turn.h と同じ決まりを、iPad の中継で使う。考え方はそちらの説明を参照。数字を変えるときは両方を見ること。
時刻は秒。音の大きさは dBFS。
"""

BELOW_DB = 10.0          # 呼んだ人の声より、これだけ小さい音は聞かない
BELOW_CLEAN_DB = 22.0    # ブラウザが雑音を消して音量をそろえる(audio.js の clean)と、同じ人の声でも大きさがこれだけ変わる
FLOOR_DB = -55.0         # これより小さい音は、誰の声でもない
ROOM_DB = 5.0            # 部屋の音より、これだけ大きくなければ声とみなさない
TAIL_OF_WAKE = 0.35      # 気づいたあとも「Hey Muse」の終わりが残っている
SPOKE = 18               # 20ms の音がこれだけ続けば、何か言った。物音や一言の「hey」は数えない
ANSWERED_SPOKE = 10      # 聞き返しには「はい」だけでもよい
BREAK = 0.6              # これだけあいたら、別の音
PAUSE = 1.2
HEARD_PAUSE = 0.3        # Muse が聞き取った文を返したあと
LISTEN = 10.0
ASKED_LISTEN = 6.0       # Muse が聞き返したあと
NOBODY = 6.0
ANSWER = 12.0
WORK = 60.0
AFTER = 0.5              # 返事のあと、続きの返事が来ないか
AFTER_PROMISE = 15.0     # 「確認しますね」のあと、結果が来るまで
WHOLE = 120.0

LISTENING, WAITING, ANSWERED = "listening", "waiting", "answered"

_MARKS = " \n。.!！」\"♪…"
_ASKS = ("?", "？", "ですか", "ますか", "ませんか", "でしょうか", "ましょうか",
         "教えてください", "選んでください", "言ってください", "話してください")
_PROMISES = ("待ちください", "待ってください", "待ってね", "待って", "ますね", "みます", "確認します", "調べます", "確認中です")

_UNFINISHED = ("、", ",", "を", "は", "が", "の", "に", "と", "で", "も", "から", "まで", "けど")
_NOTHING = ("", "hey", "help", "muse", "heymuse", "hey,muse", "ヘイ", "ミューズ", "ヘイミューズ", "ヘイ、ミューズ")


def asks(text):
    return text.rstrip(_MARKS).endswith(_ASKS)


def promises(text):
    return text.rstrip(_MARKS).endswith(_PROMISES)


def unfinished(text):
    """言いかけの文か。「えーと」や「リビングの」のあとは、続きを待つ。"""
    text = text.rstrip(_MARKS)
    return len(text) < 5 or text.endswith(_UNFINISHED)


def nothing(text):
    """呼びかけか、雑音の聞き違いだけの文か。"""
    return text.rstrip(_MARKS).replace(" ", "").lower() in _NOTHING


class OneTurn:
    def __init__(self, now, caller_db=None, room_db=-100.0, below=BELOW_DB):
        """caller_db は「Hey Muse」の声、room_db はその前の部屋の音の大きさ。ボタンで始めたときは、どちらも渡さない。"""
        self.start = self.since = now
        self.below = below
        self.known = caller_db is not None and caller_db > FLOOR_DB
        self.caller_db = caller_db if self.known else FLOOR_DB + below
        # 呼んだ人の声より below だけ小さいところ。離れた声ではそこが部屋の音に埋もれるので、部屋の音より大きくする
        self.voice_db = max(self.caller_db - below, min(room_db + ROOM_DB, self.caller_db - 4))
        self.past_wake = caller_db is None     # 「Hey Muse」を言い終えた
        self.gap_at = None     # そのあとの切れ目。続けて話したときは、切れ目がない
        self._still = 0
        self.mistaken = False  # Muse が、呼びかけか雑音だけを聞き取った
        # 呼びかけの途中から聞き始める。-100 から始めると、ならした値が上がるまでを、言い終えた切れ目と取り違える
        self.level = self.caller_db if self.known else -100.0
        self.phase = LISTENING
        self.spoke = self.answering = self.asked = False
        self.loud = 0
        self.loud_at = self.spoke_at = 0.0
        self.live_at = None
        self.said = ""
        self.why = ""          # 閉じた、または切った理由

    @property
    def open(self):
        return self.phase == LISTENING

    @property
    def holds(self):
        """まだ何も言われていない。物音だけを送ると、Muse は話しかけられたことにしてしまうので、ためておいて送らない。"""
        return self.open and not self.spoke

    def _listen(self, now):
        self.phase, self.since = LISTENING, now
        self.spoke, self.loud = False, 0
        self.loud_at = self.spoke_at = 0.0

    def _close(self, now, why):
        self.phase, self.since, self.why = WAITING, now, why

    def sound(self, at, db):
        """マイクの 20ms の大きさ。ためてあった分は、時刻をさかのぼって渡す。"""
        self.level += (db - self.level) * (0.5 if db > self.level else 0.2)
        if self.phase != LISTENING:
            return
        if not self.past_wake:
            self._still = self._still + 1 if self.level < self.voice_db else 0
            if self._still < 3 and at < self.start + TAIL_OF_WAKE:
                return
            self.past_wake = True
            if self._still >= 3:
                self.gap_at = at
        if self.level > self.caller_db and not self.known:
            self.caller_db = self.level
            self.voice_db = self.level - self.below
        if self.level < self.voice_db:
            return
        if not self.spoke and at - self.loud_at > BREAK:
            self.loud = 0
        self.loud_at = at
        self.loud += 1
        if self.loud == 1:
            self.spoke_at = at
        if self.loud >= (ANSWERED_SPOKE if self.asked else SPOKE):
            self.spoke = True

    def heard(self, now, text):
        """Muse が、聞き取った文を返した。Muse はもう答え始めるので、テレビの音が続いていても閉じる。"""
        self.mistaken = self.mistaken or nothing(text)
        if self.phase != LISTENING:
            return
        if not self.loud:
            self.spoke_at = now
        self.spoke = True
        if now - self.loud_at >= HEARD_PAUSE or not unfinished(text):
            self._close(now, "heard")

    def step(self, now, *, live, answering, working):
        """20ms ごとに呼ぶ。True なら通話を切る。answering は、返事を作っているか、鳴らしている間。"""
        if live and self.live_at is None:
            self.live_at = now
        if self.mistaken:
            self.why = "heard no request"
            return True
        over, self.answering = self.answering and not answering, answering
        if answering:
            self.phase, self.since = WAITING, now
            return False       # 話している途中では切らない
        if over:
            self.phase, self.since = ANSWERED, now
            if not working and asks(self.said):
                self._listen(now)
                self.asked = True
                self.said = ""
        if now - self.start >= WHOLE:
            self.why = "too long"
            return True
        if self.phase == LISTENING:
            if self.spoke:
                if now - self.loud_at >= PAUSE:
                    self._close(now, "pause")
                elif now - self.spoke_at >= (ASKED_LISTEN if self.asked else LISTEN):
                    self._close(now, "limit")
                return False
            # つながる前に黙って待っていた人のために、つながってから数える
            self.why = "nobody spoke"
            return live and now - max(self.live_at, self.since) >= NOBODY
        if self.phase == WAITING:
            if not live:
                self.since = now
            self.why = "work too long" if working else "no answer"
            return now - self.since >= (WORK if working else ANSWER)
        if working:            # 操作の結果を待つ。長さは通話全体の上限で決まる
            self.since = now
            return False
        self.why = "answered"
        return now - self.since >= (AFTER_PROMISE if promises(self.said) else AFTER)
