import SwiftUI

struct LaunchView: View {
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                Image(systemName: "waveform.path")
                    .font(.largeTitle.weight(.semibold))
                    .foregroundStyle(Color.teal)
                    .accessibilityHidden(true)

                Text("SlopeWatch")
                    .font(.largeTitle.weight(.bold))
                    .accessibilityAddTraits(.isHeader)
                    .accessibilityIdentifier("launch-title")

                HStack {
                    Image(systemName: "checkmark.circle")
                        .accessibilityHidden(true)
                    Text("App launched")
                        .accessibilityIdentifier("launch-status")
                }
                .font(.headline)
            }
            .frame(maxWidth: 440, alignment: .leading)
            .frame(maxWidth: .infinity)
            .padding(.horizontal, 28)
            .padding(.vertical, 48)
        }
    }
}
