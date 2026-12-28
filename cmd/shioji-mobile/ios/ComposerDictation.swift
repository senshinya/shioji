import AVFoundation
import Speech
import UIKit

/// A single foreground microphone. Only text and a level meter cross the Go bridge.
final class ComposerDictation: NSObject {
    private var id: Int?
    private var engine: AVAudioEngine?
    private var recognizer: SFSpeechRecognizer?
    private var request: SFSpeechAudioBufferRecognitionRequest?
    private var task: SFSpeechRecognitionTask?
    private var timeout: Timer?
    private var finishing = false
    private var lastText = ""
    private var previousCategory: (AVAudioSession.Category, AVAudioSession.Mode, AVAudioSession.CategoryOptions)?

    override init() {
        super.init()
        let center = NotificationCenter.default
        for name in [UIApplication.willResignActiveNotification, AVAudioSession.interruptionNotification,
                     AVAudioSession.mediaServicesWereResetNotification] {
            center.addObserver(self, selector: #selector(interrupt), name: name, object: nil)
        }
    }

    @objc private func interrupt() {
        if id != nil { close("cancel") }
    }

    func command(_ args: [String: Any]) {
        guard let token = args["id"] as? Int, let action = args["action"] as? String else { return }
        if action == "start" {
            interrupt()
            guard UIApplication.shared.applicationState == .active else {
                emit(token, "cancel")
                return
            }
            id = token
            lastText = ""
            finishing = false
            #if targetEnvironment(simulator)
            if ProcessInfo.processInfo.arguments.contains("--preview-board-dictation") {
                preview(token)
                return
            }
            #endif
            start(token)
        } else if token == id {
            if action == "cancel" { close("cancel") }
            if action == "finish" && !finishing {
                finishing = true
                stopAudio()
                if task == nil {
                    complete()
                } else {
                    request?.endAudio()
                    expire(after: 3) { $0.complete() }
                }
            }
        }
    }

    private func emit(_ token: Int, _ kind: String, _ text: String = "", level: Float = 0) {
        PluginHost.emit("shiojiUIKit", "dictation", ["id": token, "kind": kind, "text": text, "level": level])
    }

    private func start(_ token: Int) {
        let mic = AVAudioApplication.shared.recordPermission
        let speech = SFSpeechRecognizer.authorizationStatus()
        guard mic != .denied, speech != .denied, speech != .restricted else {
            close("permission", mic == .denied ? "麦克风权限已关闭" : "语音识别权限已关闭")
            return
        }
        // Never start a recording after the initiating touch was interrupted by a prompt.
        if mic == .undetermined || speech == .notDetermined {
            close("cancel")
            Task { @MainActor in
                if mic == .undetermined, !(await AVAudioApplication.requestRecordPermission()) { return }
                if speech == .notDetermined { SFSpeechRecognizer.requestAuthorization { @Sendable _ in } }
            }
            return
        }
        guard let recognizer = SFSpeechRecognizer(locale: .current),
              recognizer.supportsOnDeviceRecognition, recognizer.isAvailable else {
            close("error", "当前语言的设备端听写不可用，请稍后重试或继续打字。")
            return
        }
        let session = AVAudioSession.sharedInstance()
        let engine = AVAudioEngine()
        let input = SFSpeechAudioBufferRecognitionRequest()
        input.requiresOnDeviceRecognition = true
        input.shouldReportPartialResults = true
        input.addsPunctuation = true
        input.taskHint = .dictation
        do {
            previousCategory = (session.category, session.mode, session.categoryOptions)
            try session.setCategory(.record, mode: .measurement, options: [.allowBluetoothHFP])
            try session.setActive(true)
            let node = engine.inputNode
            let format = node.outputFormat(forBus: 0)
            guard format.sampleRate > 0, format.channelCount > 0 else {
                close("error", "麦克风不可用，请检查音频设备。")
                return
            }
            self.engine = engine
            self.request = input
            self.recognizer = recognizer
            node.installTap(onBus: 0, bufferSize: 2048, format: format) { [weak self] buffer, _ in
                input.append(buffer)
                guard let data = buffer.floatChannelData?[0], buffer.frameLength > 0 else { return }
                var peak: Float = 0
                for i in stride(from: 0, to: Int(buffer.frameLength), by: 8) { peak = max(peak, abs(data[i])) }
                let level = min(1, sqrt(peak))
                DispatchQueue.main.async {
                    guard let self, self.id == token, self.engine != nil, !self.finishing else { return }
                    self.emit(token, "level", level: level)
                }
            }
            engine.prepare()
            try engine.start()
        } catch {
            close("error", "无法启动麦克风，请检查音频设备后重试。")
            return
        }
        task = recognizer.recognitionTask(with: input) { [weak self] result, error in
            DispatchQueue.main.async {
                guard let self, self.id == token, self.task != nil else { return }
                if let text = result?.bestTranscription.formattedString, !text.isEmpty {
                    self.lastText = text
                    self.emit(token, "partial", text)
                }
                if result?.isFinal == true || error != nil {
                    if self.finishing {
                        self.complete()
                    } else if self.lastText.isEmpty {
                        self.close("error", "未能识别语音，请重试或继续打字。")
                    } else {
                        self.pause()
                    }
                }
            }
        }
        expire(after: 60) { $0.pause() }
    }

    // The user can still cancel a finished utterance, including while holding
    // in the slide-to-cancel region. Only an explicit finish can edit the draft.
    private func pause() {
        guard let token = id else { return }
        if lastText.isEmpty {
            close("error", "没有听清，请重试。")
            return
        }
        timeout?.invalidate()
        stopAudio()
        task?.cancel()
        task = nil
        request = nil
        recognizer = nil
        emit(token, "paused", lastText)
    }

    private func expire(after seconds: TimeInterval, _ body: @escaping (ComposerDictation) -> Void) {
        timeout?.invalidate()
        timeout = Timer.scheduledTimer(withTimeInterval: seconds, repeats: false) { [weak self] _ in
            if let self { body(self) }
        }
    }

    private func complete() {
        if lastText.isEmpty { close("error", "没有听清，请重试。") }
        else { close("final", lastText) }
    }

    private func stopAudio() {
        engine?.stop()
        engine?.inputNode.removeTap(onBus: 0)
        engine = nil
        if let (category, mode, options) = previousCategory {
            let session = AVAudioSession.sharedInstance()
            try? session.setActive(false, options: .notifyOthersOnDeactivation)
            try? session.setCategory(category, mode: mode, options: options)
            previousCategory = nil
        }
    }

    private func close(_ kind: String, _ text: String = "") {
        guard let token = id else { return }
        id = nil
        timeout?.invalidate()
        timeout = nil
        stopAudio()
        task?.cancel()
        task = nil
        request = nil
        recognizer = nil
        lastText = ""
        emit(token, kind, text)
    }

    #if targetEnvironment(simulator)
    private func preview(_ token: Int) {
        let text = "补上连接超时测试，确认重试期间修改的草稿不会丢失。"
        let start = Date()
        timeout = Timer.scheduledTimer(withTimeInterval: 0.05, repeats: true) { [weak self] timer in
            guard let self, self.id == token else { timer.invalidate(); return }
            let elapsed = Date().timeIntervalSince(start)
            self.emit(token, "level", level: Float(abs(sin(elapsed * 8) * cos(elapsed * 3))))
            let phrase = String(text.prefix(1 + Int(elapsed * 9)))
            if phrase != self.lastText {
                self.lastText = phrase
                self.emit(token, "partial", phrase)
            }
            if elapsed > 60 { self.pause() }
        }
    }
    #endif
}
