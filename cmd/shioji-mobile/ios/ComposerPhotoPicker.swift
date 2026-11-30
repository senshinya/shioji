import PhotosUI
import UIKit
import UniformTypeIdentifiers

final class ComposerPhotoPicker: NSObject, PHPickerViewControllerDelegate, UIAdaptivePresentationControllerDelegate {
    private struct Photo {
        let file: URL
        let name: String
    }

    private var active: (picker: PHPickerViewController, reply: PluginReply)?

    func present(from page: UIViewController, limit: Int, reply: @escaping PluginReply) {
        guard limit > 0 else {
            reply(.failure(PluginFailure("PhotoLimit", "每条消息最多添加 8 个附件")))
            return
        }
        guard active == nil, page.viewIfLoaded?.window != nil, page.presentedViewController == nil else {
            reply(.success(nil))
            return
        }
        var configuration = PHPickerConfiguration()
        configuration.filter = .images
        configuration.selectionLimit = limit
        configuration.selection = .ordered
        configuration.preferredAssetRepresentationMode = .compatible
        let picker = PHPickerViewController(configuration: configuration)
        picker.delegate = self
        active = (picker, reply)
        page.present(picker, animated: true)
        picker.presentationController?.delegate = self
    }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        guard let active, active.picker === picker else { return }
        self.active = nil
        picker.dismiss(animated: true) {
            guard !results.isEmpty else {
                active.reply(.success(nil))
                return
            }
            Task { @MainActor in
                var photos: [Photo] = []
                var failures: [String] = []
                for (index, selection) in results.enumerated() {
                    let name = results.count == 1 ? "相册图片" : "相册图片 \(index + 1)"
                    switch await Self.load(selection.itemProvider, name: name) {
                    case .success(let photo):
                        photos.append(photo)
                    case .failure(let error):
                        failures.append(error.message)
                    }
                }
                if photos.isEmpty {
                    active.reply(.failure(PluginFailure("PhotoFailed", failures.first ?? "无法读取所选图片")))
                    return
                }
                var payload: [String: Any] = [
                    "action": "photos",
                    "photos": photos.map { ["path": $0.file.path, "name": $0.name] }
                ]
                if !failures.isEmpty {
                    payload["warning"] = "已跳过 \(failures.count) 张无法处理的图片"
                }
                active.reply(.success(payload))
            }
        }
    }

    func presentationControllerDidDismiss(_ controller: UIPresentationController) {
        guard let active, controller.presentedViewController === active.picker else { return }
        self.active = nil
        active.reply(.success(nil))
    }

    private static func load(_ provider: NSItemProvider, name: String) async -> Result<Photo, PluginFailure> {
        let png = provider.hasItemConformingToTypeIdentifier(UTType.png.identifier)
        return await withCheckedContinuation { continuation in
            _ = provider.loadObject(ofClass: UIImage.self) { object, _ in
                guard let image = object as? UIImage else {
                    continuation.resume(returning: .failure(PluginFailure("PhotoFailed", "无法读取\(name)")))
                    return
                }
                guard let encoded = Self.encode(image, preferPNG: png) else {
                    continuation.resume(returning: .failure(PluginFailure("PhotoFailed", "无法读取\(name)，或图片超过 8 MiB")))
                    return
                }
                let file = FileManager.default.temporaryDirectory.appendingPathComponent("shioji-photo-" + UUID().uuidString)
                do {
                    try encoded.data.write(to: file, options: [.atomic, .completeFileProtection])
                    continuation.resume(returning: .success(Photo(file: file, name: name + encoded.suffix)))
                } catch {
                    continuation.resume(returning: .failure(PluginFailure("PhotoFailed", "无法暂存\(name)")))
                }
            }
        }
    }

    static func encode(_ image: UIImage, preferPNG: Bool) -> (data: Data, suffix: String)? {
        let maxBytes = 8 << 20
        let maxPixels: Double = 16_000_000
        var candidate = image
        if let cg = image.cgImage {
            let pixels = Double(cg.width) * Double(cg.height)
            if pixels > maxPixels {
                let scale = sqrt(maxPixels / pixels)
                let size = CGSize(width: max(1, floor(Double(cg.width) * scale)), height: max(1, floor(Double(cg.height) * scale)))
                let format = UIGraphicsImageRendererFormat()
                format.scale = 1
                candidate = UIGraphicsImageRenderer(size: size, format: format).image { _ in
                    image.draw(in: CGRect(origin: .zero, size: size))
                }
            }
        }
        if preferPNG, let data = candidate.pngData(), data.count <= maxBytes {
            return (data, ".png")
        }
        for quality in [CGFloat(0.9), 0.78, 0.65, 0.5] {
            if let data = candidate.jpegData(compressionQuality: quality), data.count <= maxBytes {
                return (data, ".jpg")
            }
        }
        if let cg = candidate.cgImage {
            let size = CGSize(width: max(1, floor(Double(cg.width) * 0.5)), height: max(1, floor(Double(cg.height) * 0.5)))
            let format = UIGraphicsImageRendererFormat()
            format.scale = 1
            let smaller = UIGraphicsImageRenderer(size: size, format: format).image { _ in
                candidate.draw(in: CGRect(origin: .zero, size: size))
            }
            if let data = smaller.jpegData(compressionQuality: 0.75), data.count <= maxBytes {
                return (data, ".jpg")
            }
        }
        return nil
    }
}
